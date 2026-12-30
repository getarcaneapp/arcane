package backup

import (
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"maps"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"uuid"

	"github.com/italypaleale/francis/actor"
	"golang.org/x/sync/errgroup"
	"gorm.io/gorm"

	mobyContainer "github.com/moby/moby/api/types/container"
	mobyMount "github.com/moby/moby/api/types/mount"
	mobyClient "github.com/moby/moby/client"

	kit "kit.getarcane.app"
	"kit.getarcane.app/acfs"
	"kit.getarcane.app/docker"
	"kit.getarcane.app/sys/crypto"
	"kit.getarcane.app/updater/labels"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/database"
	destinationInternal "getarcane.dev/arcane/v3/internal/destination"
	dockerInternal "getarcane.dev/arcane/v3/internal/docker"
	imageInternal "getarcane.dev/arcane/v3/internal/image"
	"getarcane.dev/arcane/v3/internal/middleware"
	"getarcane.dev/arcane/v3/internal/scheduler/flow"
	"getarcane.dev/arcane/v3/internal/scheduler/jobcontext"
	"getarcane.dev/arcane/v3/internal/scheduler/runs"
	"getarcane.dev/arcane/v3/internal/scheduler/schedule"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	"getarcane.dev/arcane/v3/pkg/podman"
	"getarcane.dev/arcane/v3/pkg/projects"
	"getarcane.dev/arcane/v3/pkg/remotestore"
	"getarcane.dev/arcane/v3/pkg/rustic"
	"getarcane.dev/arcane/v3/pkg/s3"
	"getarcane.dev/arcane/v3/pkg/selfcontainer"
	"getarcane.dev/arcane/v3/pkg/volumes"
	"getarcane.dev/types/v3"
)

type (
	Repository struct {
		ID          string
		Environment []string
		Mounts      []mobyMount.Mount
	}

	Snapshot struct {
		ID   string   `json:"id"`
		Tags []string `json:"-"`
		Size int64    `json:"-"`
	}

	VolumeOwner struct {
		UID  uint32
		GID  uint32
		Mode int64
	}

	HelperExec func(ctx context.Context, containerID, execUser string, cmd []string) (string, string, error)

	rusticSnapshotOutput struct {
		ID      string `json:"id"`
		Summary struct {
			TotalBytesProcessed int64 `json:"total_bytes_processed"`
		} `json:"summary"`
	}

	RestoreOptions struct {
		SourcePath      string
		DestinationPath string
		ExtraMounts     []mobyMount.Mount
		Globs           []string
		DeleteExtra     bool
		TrustExisting   bool
	}

	SourceMountOptions struct {
		ContainerPath string
		Target        string
		Mounts        []mobyContainer.MountPoint
		InContainer   bool
		Writable      bool
	}

	LocalRepositoryOptions struct {
		ReadOnly bool
	}

	PasswordOptions struct {
		ReadOnly bool
	}

	RepositoryAccess struct {
		Password  string
		Snapshots []DiscoveredSnapshot // Nil unless password verification returned a listing, which may be empty.
	}

	DestinationOptions struct {
		Local  bool
		Remote bool
	}

	CreateSnapshotInput struct {
		Mounts  []mobyMount.Mount
		Sources []string
		AsPath  string
		Tags    []string
		Globs   []string
	}

	Engine struct {
		imageService *imageInternal.ImageService
		settings     *settingsInternal.SettingsService
		admission    *runs.Admission
		db           *database.DB
		repositories map[string]chan struct{}
		queuedStats  map[string]*queuedStats
		// held parks admission a manual start won until the run that won it takes it over.
		held      map[types.SchedulerAdmissionKey]heldLease
		Authorize func(context.Context, types.BackupRequester) error
		ctx       context.Context
		cancel    context.CancelFunc
		mu        sync.Mutex
	}

	heldLease struct {
		lease *runs.Lease
		run   string
	}

	heldRepository struct {
		engine *Engine
		id     string
	}

	DiscoveredSnapshot struct {
		ID string `json:"id"`
		snapshotDetails
	}

	snapshotDetails struct {
		Time    time.Time `json:"time"`
		Label   string    `json:"label"`
		Tags    []string  `json:"tags"`
		Summary struct {
			TotalBytesProcessed int64 `json:"total_bytes_processed"`
		} `json:"summary"`
	}

	// Embedded pointers distinguish absent keys from explicit nulls or empty IDs.
	snapshotEntry struct {
		Snapshot *struct {
			ID string `json:"id"`
		} `json:",embed"`
		Group *struct {
			Snapshots []*snapshotEntry `json:"snapshots"`
		} `json:",embed"`
		snapshotDetails
	}

	DiscoveredRecords[T any] struct {
		ID       func(entry T) string
		Existing func(ctx context.Context, ids []string) ([]T, error)
		Create   func(ctx context.Context, entry T) error
		Entries  []T
	}

	RecoveryKeyStore struct {
		db *database.DB
	}

	PolicyReconciliation[U any] struct {
		UpdateID          func(U) string
		Build             func(ctx context.Context, policy *Policy, update U) error
		Unregister        func(ctx context.Context, policyID string)
		Reschedule        func(ctx context.Context, policy *Policy)
		Kind              string
		SubjectID         string
		Domain            string
		AllowCreateWithID bool
	}

	ScheduledRemoteRequest struct {
		DestinationID string
		Root          string
		Tables        []string
	}

	Policies struct {
		db *database.DB
		sync.Mutex
	}

	RemoteCheck struct {
		RemoteDestinations *destinationInternal.RemoteDestinationService
		Settings           *settingsInternal.SettingsService
		Reschedule         func(ctx context.Context, policy *Policy)
		Root               string
		Tables             []string
	}

	VolumeRepository struct {
		deps           VolumeRepositoryDependencies
		legacyPassword string
		rekeyed        sync.Map
	}

	VolumeRepositoryDependencies struct {
		Docker             *dockerInternal.DockerClientService
		Engine             *Engine
		Settings           *settingsInternal.SettingsService
		RemoteDestinations *destinationInternal.RemoteDestinationService
		RecoveryKeys       *RecoveryKeyStore
		BackupVolumeName   string
		EncryptionKey      string
	}

	Containers struct {
		Docker *dockerInternal.DockerClientService
		Stop   func(ctx context.Context, containerID string, user types.Actor) error
		Start  func(ctx context.Context, containerID string, user types.Actor) error
	}

	ContainerScope struct {
		Volumes             []string
		RefuseArcaneWriters bool
	}

	DestinationRequest struct {
		Class              error
		RemoteDestinations *destinationInternal.RemoteDestinationService
		Domain             string
		Destination        string
		S3DestinationID    string
		Default            DestinationOptions
	}

	RunSnapshots struct {
		LocalID          *string
		RemoteID         *string
		S3DestinationID  *string
		Size             *int64
		RemoteInstanceID string
	}

	SnapshotRun struct {
		Snapshots RunSnapshots
		RunID     string
		Label     string
		Tags      []string
		DestinationOptions
	}

	SnapshotWrite struct {
		Capture func(ctx context.Context, repository Repository, password string) (Snapshot, error)
		Save    func(ctx context.Context) error
	}

	RunWatch struct {
		Flow     *flow.Engine
		Workflow *flow.Workflow
		Fail     func(ctx context.Context, backupID, message string) error
	}

	remoteRepositoryKey struct {
		destinationID string
		instanceID    string
	}
)

const (
	VolumeAdmissionScope           = "volume-backup"
	ProjectSnapshotTag             = "arcane-kind:project"
	VolumeOwnerTagPrefix           = "arcane-owner:"
	ProjectTargetType              = "project_backup"
	ProjectRestoreAction           = "restore_project_backup"
	ProjectDiscoveryPendingKey     = "projectBackupDiscoveryPending"
	SystemAdmissionScope           = "system-backup"
	SystemAdmissionID              = "system"
	RecoveryKeyConfigID            = "system-recovery"
	RunKeyPrefix                   = "run:"
	VolumeRoot                     = "arcane-volume-backups"
	EnvironmentSystemRoot          = "arcane-environment-recovery"
	rusticRepositoryMissingMessage = "No repository config file found"
	rusticWrongPasswordMessage     = "No suitable key found"
	rusticPathMissingMessage       = "not found in tree"
	rusticNotFolderMessage         = "` is not a directory."
	DeletionBatchSize              = 500
	dataDirectory                  = "data"

	RemoteDisabledMessage = "Remote backup storage is missing. Remote backups were disabled; edit the policy to resume."

	admissionWait = 6 * time.Hour

	volumeRepositoryPath     = "/repository/volumes"
	localVolumeRepositoryID  = "volumes:local"
	legacyVolumePasswordSalt = "arcane-volume-backups:"
	legacyEncryptionKey      = "arcane-dev-key-32-characters!!!"

	containerRecoveryTimeout  = 30 * time.Second
	containerRecoveryInterval = 500 * time.Millisecond
)

var (
	ErrRecoveryKeyNotConfigured = errors.New("recovery key is not configured")
	ErrBackupSettled            = errors.New("the checkpointed backup already failed")
	RecoveryKeyFormat           = regexp.MustCompile(`^[A-Z2-7]{6}(-[A-Z2-7]{6}){7}$`)

	ErrRemoteRepositoryMissing = errors.New("remote backup storage is missing")
	ErrRemoteOnlyDisabled      = errors.New("the policy's only destination is missing its remote repository, so the policy was disabled")
	ErrRepositoryMissing       = errors.New("the backup repository does not exist")
	ErrWrongRepositoryPassword = errors.New("the key does not open the backup repository")

	VolumeRepositoryTables = []string{"volume_backups", "project_backups"}
)

func RootSnapshotInput(source mobyMount.Mount, tags ...string) CreateSnapshotInput {
	return CreateSnapshotInput{Mounts: []mobyMount.Mount{source}, Sources: []string{source.Target}, AsPath: "/", Tags: tags}
}

func snapshotCommand(label string, input CreateSnapshotInput) ([]string, error) {
	if len(input.Sources) == 0 {
		return nil, errors.New("at least one snapshot source is required")
	}
	if input.AsPath != "" && len(input.Sources) > 1 {
		return nil, errors.New("a snapshot path rewrite requires a single source")
	}
	command := []string{"backup", "--init", "--json", "--host", "arcane", "--label", label}
	for _, tag := range input.Tags {
		command = append(command, "--tag", tag)
	}
	for _, glob := range input.Globs {
		command = append(command, "--glob", glob)
	}
	if input.AsPath != "" {
		command = append(command, "--as-path", input.AsPath)
	}
	command = append(command, "--")
	return append(command, input.Sources...), nil
}

func NewRequester(ctx context.Context, requestedBy types.Actor, environmentID, permission string) types.BackupRequester {
	keyID, _ := ctx.Value(middleware.ContextKeyApiKeyID).(string)
	return types.BackupRequester{UserID: requestedBy.ID, APIKeyID: keyID, EnvironmentID: environmentID, Permission: permission}
}

func NewResourceRequester(ctx context.Context, requestedBy types.Actor, environmentID, permission, resourceType, resourceID string) types.BackupRequester {
	keyID, _ := ctx.Value(middleware.ContextKeyApiKeyID).(string)
	return types.BackupRequester{ //exhaustruct:enforce
		UserID:        requestedBy.ID,
		APIKeyID:      keyID,
		EnvironmentID: environmentID,
		Permission:    permission,
		ResourceType:  resourceType,
		ResourceID:    resourceID,
	}
}

func NewEngine(
	admission *runs.Admission,
	imageService *imageInternal.ImageService,
	settings *settingsInternal.SettingsService,
	db *database.DB,
	authorize func(context.Context, types.BackupRequester) error,
) *Engine {
	ctx, cancel := context.WithCancel(context.Background()) //nolint:forbidigo // Queued stats refreshes outlive requests and stop with the engine.
	return &Engine{
		imageService: imageService,
		settings:     settings,
		admission:    admission,
		db:           db,
		Authorize:    authorize,
		ctx:          ctx,
		cancel:       cancel,
		repositories: make(map[string]chan struct{}),
		queuedStats:  make(map[string]*queuedStats),
		held:         make(map[types.SchedulerAdmissionKey]heldLease),
	}
}

func (e *Engine) TryAcquireRun(ctx context.Context, scope, id string) (*runs.Lease, bool, error) {
	return e.admission.TryAcquire(ctx, types.SchedulerAdmissionKey{Scope: scope, ID: id})
}

// AwaitRun waits for the admission so overlapping backups run in turn instead of skipping.
func (e *Engine) AwaitRun(ctx context.Context, scope, id string) (*runs.Lease, error) {
	key := types.SchedulerAdmissionKey{Scope: scope, ID: id}
	lease, admitted, err := e.admission.TryAcquire(ctx, key)
	if err != nil || admitted {
		return lease, err
	}
	slog.InfoContext(ctx, "Backup waiting for another backup to finish", "scope", scope)
	waitCtx, cancel := context.WithTimeout(ctx, admissionWait)
	defer cancel()
	lease, err = e.admission.Acquire(waitCtx, key)
	if err != nil && ctx.Err() == nil && errors.Is(err, context.DeadlineExceeded) {
		return nil, common.Classify(common.ErrTimeout, fmt.Errorf("timed out after %s waiting for another backup to finish", admissionWait))
	}
	return lease, err
}

func (e *Engine) Hold(scope, id, run string, lease *runs.Lease) func(context.Context) {
	key := types.SchedulerAdmissionKey{Scope: scope, ID: id}
	e.mu.Lock()
	e.held[key] = heldLease{run: run, lease: lease}
	e.mu.Unlock()
	return func(ctx context.Context) {
		e.mu.Lock()
		untaken := e.held[key].lease == lease
		if untaken {
			delete(e.held, key)
		}
		e.mu.Unlock()
		if untaken {
			lease.Release(ctx)
		}
	}
}

func (e *Engine) AcquireRun(ctx context.Context, scope, id, run string) (*runs.Lease, bool, error) {
	key := types.SchedulerAdmissionKey{Scope: scope, ID: id}
	e.mu.Lock()
	held, ok := e.held[key]
	if ok = ok && run != "" && held.run == run; ok {
		delete(e.held, key)
	}
	e.mu.Unlock()
	if ok {
		return held.lease, true, nil
	}
	return e.TryAcquireRun(ctx, scope, id)
}

func (e *Engine) Stop(ctx context.Context) error {
	e.mu.Lock()
	held := e.held
	e.held = make(map[types.SchedulerAdmissionKey]heldLease)
	e.cancel()
	for id, queued := range e.queuedStats {
		queued.timer.Stop()
		delete(e.queuedStats, id)
	}
	e.mu.Unlock()
	for _, held := range held {
		held.lease.Release(ctx)
	}
	return nil
}

func (e *Engine) CreateSnapshot(ctx context.Context, dockerClient *mobyClient.Client, repository Repository, password, label string, input CreateSnapshotInput) (Snapshot, error) {
	command, err := snapshotCommand(label, input)
	if err != nil {
		return Snapshot{}, err
	}
	output, err := e.run(ctx, dockerClient, repository, password, command, input.Mounts...)
	if exitErr, ok := errors.AsType[*rustic.ExitError](err); ok && exitErr.Code == rustic.ExitIncompleteSnapshot {
		slog.WarnContext(ctx, "Rustic created an incomplete snapshot because some source files could not be read", "label", label, "rusticMessage", exitErr.Message)
		err = nil
	}
	if err != nil {
		return Snapshot{}, err
	}
	var decoded rusticSnapshotOutput
	if unmarshalErr := json.Unmarshal([]byte(output), &decoded); unmarshalErr != nil {
		return Snapshot{}, fmt.Errorf("failed to decode Rustic snapshot: %w", unmarshalErr)
	}
	if decoded.ID == "" {
		return Snapshot{}, errors.New("rustic did not return a snapshot ID")
	}
	e.queueStats(ctx, dockerClient, repository, password)
	return Snapshot{ID: decoded.ID, Size: decoded.Summary.TotalBytesProcessed}, nil
}

func (e *Engine) RestoreSnapshot(ctx context.Context, dockerClient *mobyClient.Client, repository Repository, password, snapshotID string, target mobyMount.Mount, options RestoreOptions) error {
	command := RestoreCommand(snapshotID, cmp.Or(options.DestinationPath, target.Target), options)
	mounts := append([]mobyMount.Mount{target}, options.ExtraMounts...)
	_, err := e.run(ctx, dockerClient, repository, password, command, mounts...)
	if runtime.GOOS == "windows" && options.DeleteExtra {
		firstErr := err
		if _, err = e.run(ctx, dockerClient, repository, password, command, mounts...); err == nil && firstErr != nil {
			slog.WarnContext(ctx, "first restore pass failed, verifying the result again", "snapshot", snapshotID, "error", firstErr)
			_, err = e.run(ctx, dockerClient, repository, password, command, mounts...)
		}
	}
	return snapshotPathError(err, options.SourcePath)
}

func snapshotPathError(err error, filePath string) error {
	exitErr, exited := errors.AsType[*rustic.ExitError](err)
	if exited && (strings.Contains(exitErr.Message, rusticPathMissingMessage) || strings.Contains(exitErr.Message, rusticNotFolderMessage)) {
		return common.Classify(common.ErrNotFound, fmt.Errorf("%s does not exist in this backup", filePath))
	}
	return err
}

func RestoreCommand(snapshotID, destination string, options RestoreOptions) []string {
	command := []string{"restore"}
	if !options.TrustExisting {
		command = append(command, "--verify-existing")
	}
	if options.DeleteExtra {
		command = append(command, "--delete")
	}
	for _, glob := range options.Globs {
		command = append(command, "--glob", glob)
	}
	return append(command, "--", snapshotID+":/"+strings.TrimPrefix(options.SourcePath, "/"), destination)
}

func (e *Engine) ListSnapshotFiles(ctx context.Context, dockerClient *mobyClient.Client, repository Repository, password, snapshotID, filePath string, recursive bool) ([]string, error) {
	command := []string{"ls", "--json"}
	if recursive {
		command = append(command, "--recursive")
	}
	filePath = strings.TrimSpace(filePath)
	cleanedPath := strings.Trim(filePath, "/")
	source := snapshotID + ":/" + cleanedPath
	if cleanedPath != "" && strings.HasSuffix(filePath, "/") {
		source += "/"
	}
	command = append(command, "--", source)
	ctx, unlock, err := e.lockRepository(ctx, repository.ID, true)
	if err != nil {
		return nil, fmt.Errorf("failed to list Rustic snapshot: %w", err)
	}
	defer unlock()
	var (
		group              errgroup.Group
		output, longOutput string
	)
	group.Go(func() error {
		var runErr error
		if output, runErr = e.runContainer(ctx, dockerClient, repository, password, command); runErr != nil {
			return fmt.Errorf("failed to list Rustic snapshot: %w", snapshotPathError(runErr, cleanedPath))
		}
		return nil
	})
	if !recursive {
		// Rustic's JSON listing omits node types; the stable long listing restores them.
		longCommand := slices.Clone(command)
		longCommand[1] = "--long"
		group.Go(func() error {
			var runErr error
			if longOutput, runErr = e.runContainer(ctx, dockerClient, repository, password, longCommand); runErr != nil {
				return fmt.Errorf("failed to list Rustic snapshot metadata: %w", snapshotPathError(runErr, cleanedPath))
			}
			return nil
		})
	}
	if waitErr := group.Wait(); waitErr != nil {
		return nil, waitErr
	}
	var files []string
	if unmarshalErr := json.Unmarshal([]byte(output), &files); unmarshalErr != nil {
		return nil, fmt.Errorf("failed to decode Rustic file list: %w", unmarshalErr)
	}
	for i, file := range files {
		files[i] = filepath.ToSlash(file)
	}
	if name := path.Base(cleanedPath); len(files) == 1 && path.Base(files[0]) == name {
		_, probeErr := e.runContainer(ctx, dockerClient, repository, password, []string{"ls", "--json", "--", source + name + "/"})
		if probeErr = snapshotPathError(probeErr, cleanedPath); errors.Is(probeErr, common.ErrNotFound) {
			return nil, common.Classify(common.ErrNotFound, fmt.Errorf("%s is a file, not a folder, in this backup", cleanedPath))
		}
		if probeErr != nil {
			return nil, fmt.Errorf("failed to list Rustic snapshot: %w", probeErr)
		}
	}
	if !recursive {
		if files, err = markSnapshotDirectories(files, longOutput); err != nil {
			return nil, err
		}
	}
	return qualifySnapshotListing(files, cleanedPath), nil
}

func qualifySnapshotListing(files []string, prefix string) []string {
	qualified := slices.Clone(files)
	if prefix == "" {
		return qualified
	}
	for index, file := range qualified {
		qualified[index] = path.Join(prefix, strings.TrimPrefix(strings.TrimPrefix(file, "./"), "/")) + kit.Ternary(strings.HasSuffix(file, "/"), "/", "")
	}
	return qualified
}

func markSnapshotDirectories(files []string, longOutput string) ([]string, error) {
	if len(files) == 0 {
		if strings.TrimSpace(longOutput) != "" {
			return nil, errors.New("rustic file and metadata listings have different lengths")
		}
		return []string{}, nil
	}
	lines := strings.Split(strings.ReplaceAll(strings.TrimSpace(longOutput), "\r\n", "\n"), "\n")
	if len(lines) != len(files) {
		return nil, errors.New("rustic file and metadata listings have different lengths")
	}
	marked := slices.Clone(files)
	for index, line := range lines {
		if line == "" {
			return nil, errors.New("rustic returned empty file metadata")
		}
		if line[0] == 'd' && !strings.HasSuffix(marked[index], "/") {
			marked[index] += "/"
		}
	}
	return marked, nil
}

func (e *Engine) ReadSnapshotTextFile(ctx context.Context, dockerClient *mobyClient.Client, repository Repository, password, snapshotID, filePath string) (string, error) {
	output, err := e.run(ctx, dockerClient, repository, password, []string{
		"dump", "--archive", "content", "--", snapshotID + ":/" + strings.TrimPrefix(filePath, "/"),
	})
	if err != nil {
		return "", fmt.Errorf("failed to read Rustic snapshot file: %w", err)
	}
	return output, nil
}

func RunSnapshotTag(runID string) string { return "arcane-run:" + runID }

func ReadVolumeOwnerTag(ctx context.Context, exec HelperExec, containerID string) (string, error) {
	stdout, _, err := exec(ctx, containerID, "", []string{"stat", "-c", "%u:%g:%a", "/volume"})
	if err != nil {
		return "", fmt.Errorf("read the owner of the volume root: %w", err)
	}
	tag := VolumeOwnerTagPrefix + strings.TrimSpace(stdout)
	if _, ok := VolumeOwnerFromTags([]string{tag}); !ok {
		return "", fmt.Errorf("unexpected owner of the volume root: %q", strings.TrimSpace(stdout))
	}
	return tag, nil
}

func VolumeOwnerFromTags(tags []string) (VolumeOwner, bool) {
	for _, tag := range tags {
		value, found := strings.CutPrefix(tag, VolumeOwnerTagPrefix)
		if !found {
			continue
		}
		fields := strings.Split(value, ":")
		if len(fields) != 3 {
			return VolumeOwner{}, false
		}
		uid, uidErr := strconv.ParseUint(fields[0], 10, 32)
		gid, gidErr := strconv.ParseUint(fields[1], 10, 32)
		mode, modeErr := strconv.ParseInt(fields[2], 8, 64)
		if uidErr != nil || gidErr != nil || modeErr != nil || mode < 0 || mode > 0o7777 {
			return VolumeOwner{}, false
		}
		return VolumeOwner{
			UID:  uint32(uid),
			GID:  uint32(gid),
			Mode: mode,
		}, true
	}
	return VolumeOwner{}, false
}

func (o VolumeOwner) Apply(ctx context.Context, exec HelperExec, containerID string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	if _, _, err := exec(ctx, containerID, "", []string{
		"sh",
		"-c",
		`[ "$(stat -c %u:%g:%a /volume)" = "$1" ] || { chown "$2" /volume && chmod "$3" /volume; }`,
		"sh",
		fmt.Sprintf("%d:%d:%s", o.UID, o.GID, strconv.FormatInt(o.Mode&0o7777, 8)),
		fmt.Sprintf("%d:%d", o.UID, o.GID),
		strconv.FormatInt(o.Mode&0o7777, 8),
	}); err != nil {
		return fmt.Errorf("failed to restore volume root ownership and mode: %w", err)
	}
	return nil
}

func (s DiscoveredSnapshot) RunID() string {
	for _, tag := range s.Tags {
		if runID, ok := strings.CutPrefix(tag, RunSnapshotTag("")); ok && runID != "" {
			return runID
		}
	}
	return ""
}

func SnapshotIDSet(ids []string) map[string]struct{} {
	known := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		known[id] = struct{}{}
	}
	return known
}

func RecordDiscovered[T any](ctx context.Context, records DiscoveredRecords[T]) (int, error) {
	if len(records.Entries) == 0 {
		return 0, nil
	}
	ids := make([]string, len(records.Entries))
	for index, entry := range records.Entries {
		ids[index] = records.ID(entry)
	}
	recorded := make(map[string]bool, len(ids))
	for batch := range slices.Chunk(ids, DeletionBatchSize) {
		existing, err := records.Existing(ctx, batch)
		if err != nil {
			return 0, err
		}
		for _, entry := range existing {
			recorded[records.ID(entry)] = true
		}
	}
	created := 0
	for _, entry := range records.Entries {
		if recorded[records.ID(entry)] {
			continue
		}
		if createErr := records.Create(ctx, entry); createErr != nil {
			return created, fmt.Errorf("failed to save discovered backup: %w", createErr)
		}
		recorded[records.ID(entry)] = true
		created++
	}
	return created, nil
}

func (e *Engine) ConfirmRunSnapshot(ctx context.Context, dockerClient *mobyClient.Client, repository Repository, password, runID, snapshotID string) (Snapshot, error) {
	if !fullSnapshotID(snapshotID) {
		return Snapshot{}, errors.New("a full snapshot ID is required")
	}
	command := []string{"tag", "--add", RunSnapshotTag(runID), "--", snapshotID}
	if _, err := e.run(ctx, dockerClient, repository, password, command); err != nil {
		return Snapshot{}, err
	}
	// Tagging rewrites the snapshot and changes its ID.
	snapshot, found, err := e.FindRunSnapshot(ctx, dockerClient, repository, password, runID, "")
	if err != nil {
		return Snapshot{}, err
	}
	if !found {
		return Snapshot{}, errors.New("confirmed backup snapshot is unavailable")
	}
	return snapshot, nil
}

func (e *Engine) FindRunSnapshot(ctx context.Context, dockerClient *mobyClient.Client, repository Repository, password, runID, snapshotID string) (Snapshot, bool, error) {
	snapshots, err := e.ListSnapshots(ctx, dockerClient, repository, password, kit.Ternary(snapshotID == "", nil, []string{snapshotID})...)
	if err != nil && snapshotID != "" {
		return Snapshot{}, false, fmt.Errorf("recorded backup snapshot is unavailable: %w", err)
	}
	if err != nil {
		return Snapshot{}, false, err
	}
	var found Snapshot
	for _, snapshot := range snapshots {
		if !kit.Ternary(snapshotID == "", slices.Contains(snapshot.Tags, RunSnapshotTag(runID)), snapshot.ID == snapshotID) {
			continue
		}
		if found.ID != "" {
			return Snapshot{}, false, errors.New("multiple snapshots match the backup run")
		}
		found = Snapshot{
			ID:   snapshot.ID,
			Tags: snapshot.Tags,
			Size: snapshot.Summary.TotalBytesProcessed,
		}
	}
	if snapshotID != "" && found.ID == "" {
		return Snapshot{}, false, errors.New("recorded backup snapshot is unavailable")
	}
	return found, found.ID != "", nil
}

func (e *Engine) ListSnapshots(ctx context.Context, dockerClient *mobyClient.Client, repository Repository, password string, ids ...string) ([]DiscoveredSnapshot, error) {
	output, err := e.run(ctx, dockerClient, repository, password, append([]string{"snapshots", "--json", "--"}, ids...))
	if err != nil && strings.Contains(err.Error(), rusticRepositoryMissingMessage) {
		return nil, fmt.Errorf("%w: %w", ErrRepositoryMissing, err)
	}
	if err != nil && strings.Contains(err.Error(), rusticWrongPasswordMessage) {
		return nil, fmt.Errorf("%w: %w", ErrWrongRepositoryPassword, err)
	}
	if err != nil {
		return nil, err
	}
	return decodeSnapshots(output)
}

func decodeSnapshots(output string) ([]DiscoveredSnapshot, error) {
	trimmedOutput := strings.TrimSpace(output)
	if trimmedOutput == "" || trimmedOutput[0] != '[' {
		return nil, errors.New("invalid Rustic snapshot listing: expected an array")
	}
	var entries []*snapshotEntry
	if err := json.UnmarshalRead(strings.NewReader(output), &entries); err != nil {
		return nil, fmt.Errorf("failed to decode Rustic snapshots: %w", err)
	}

	snapshots := make([]DiscoveredSnapshot, 0, len(entries))
	for index, entry := range entries {
		if entry == nil {
			return nil, fmt.Errorf("invalid Rustic snapshot listing entry %d: expected an object", index)
		}
		grouped := entry.Group != nil
		if (entry.Snapshot != nil) == grouped {
			return nil, fmt.Errorf("invalid Rustic snapshot listing entry %d: expected an ID or snapshot group", index)
		}
		if grouped != (entries[0].Group != nil) {
			return nil, errors.New("invalid Rustic snapshot listing: mixed flat and grouped entries")
		}
		members := []*snapshotEntry{entry}
		if grouped {
			members = entry.Group.Snapshots
			if members == nil {
				return nil, fmt.Errorf("invalid Rustic snapshot group %d: expected a snapshots array", index)
			}
		}
		for memberIndex, member := range members {
			if member == nil {
				return nil, fmt.Errorf("invalid Rustic snapshot group %d entry %d: expected a snapshot object", index, memberIndex)
			}
			if member.Group != nil {
				return nil, fmt.Errorf("invalid Rustic snapshot group %d entry %d: expected a flat snapshot object", index, memberIndex)
			}
			if member.Snapshot == nil || !fullSnapshotID(member.Snapshot.ID) {
				if grouped {
					return nil, fmt.Errorf("invalid Rustic snapshot group %d entry %d: invalid full snapshot ID", index, memberIndex)
				}
				return nil, fmt.Errorf("invalid Rustic snapshot listing entry %d: invalid full snapshot ID", index)
			}
			snapshots = append(snapshots, DiscoveredSnapshot{ //exhaustruct:enforce
				ID:              member.Snapshot.ID,
				snapshotDetails: member.snapshotDetails,
			})
		}
	}
	return snapshots, nil
}

func fullSnapshotID(id string) bool {
	if len(id) != 64 {
		return false
	}
	_, err := hex.DecodeString(id)
	return err == nil
}

func (e *Engine) ForgetSnapshots(ctx context.Context, dockerClient *mobyClient.Client, repository Repository, password string, snapshotIDs []string) error {
	requested := make([]string, 0, len(snapshotIDs))
	for _, id := range snapshotIDs {
		if !fullSnapshotID(id) {
			return errors.New("a full snapshot ID is required")
		}
		requested = append(requested, strings.ToLower(id))
	}
	requested = kit.Unique(requested)
	_, unlock, err := e.lockRepository(ctx, repository.ID, true)
	if err != nil {
		return err
	}
	defer unlock()
	output, err := e.runContainer(ctx, dockerClient, repository, password, []string{"snapshots", "--json"})
	if err != nil && strings.Contains(err.Error(), rusticRepositoryMissingMessage) {
		return nil
	}
	if err != nil {
		return err
	}
	snapshots, err := decodeSnapshots(output)
	if err != nil {
		return err
	}
	existing := make(map[string]string, len(snapshots))
	for _, snapshot := range snapshots {
		existing[strings.ToLower(snapshot.ID)] = snapshot.ID
	}
	var listed []string
	for _, id := range requested {
		if listedID, found := existing[id]; found {
			listed = append(listed, listedID)
		}
	}
	if len(listed) == 0 && len(requested) > 0 {
		slog.DebugContext(ctx, "No requested snapshots found in repository; skipping forget", "repositoryId", repository.ID, "requested", requested)
		return nil
	}
	if len(listed) == 0 {
		if _, err = e.runContainer(ctx, dockerClient, repository, password, []string{"prune"}); err != nil {
			return err
		}
		e.queueStats(ctx, dockerClient, repository, password)
		return nil
	}
	defer e.queueStats(ctx, dockerClient, repository, password)
	batches := slices.Collect(slices.Chunk(listed, DeletionBatchSize))
	for i, batch := range batches {
		command := slices.Concat([]string{"forget"}, kit.Ternary(i == len(batches)-1, []string{"--prune"}, nil), []string{"--"}, batch)
		if _, err = e.runContainer(ctx, dockerClient, repository, password, command); err != nil {
			return err
		}
	}
	return nil
}

func (e *Engine) ChangeRepositoryPassword(ctx context.Context, dockerClient *mobyClient.Client, repository Repository, currentPassword, newPassword string) error {
	if strings.TrimSpace(newPassword) == "" {
		return errors.New("new repository password is required")
	}
	if _, err := e.run(ctx, dockerClient, repository, currentPassword, []string{"key", "password", "--new-password", newPassword}); err != nil {
		return err
	}
	e.queueStats(ctx, dockerClient, repository, newPassword)
	return nil
}

func (e *Engine) RekeyRepository(ctx context.Context, dockerClient *mobyClient.Client, repository Repository, newPassword string, currentPasswords ...string) (string, error) {
	_, err := e.ListSnapshots(ctx, dockerClient, repository, newPassword)
	if err == nil || errors.Is(err, ErrRepositoryMissing) {
		return "", nil
	}
	for _, candidate := range currentPasswords {
		if candidate == "" || candidate == newPassword {
			continue
		}
		if changeErr := e.ChangeRepositoryPassword(ctx, dockerClient, repository, candidate, newPassword); changeErr == nil {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("backup repository %s does not open with the recovery key: %w", repository.ID, err)
}

func (e *Engine) RekeyRepositories(ctx context.Context, dockerClient *mobyClient.Client, repositories []Repository, newPassword string, currentPasswords ...string) error {
	type rekeyed struct {
		previous   string
		repository Repository
	}
	changed := make([]rekeyed, 0, len(repositories))
	for _, repository := range repositories {
		previous, err := e.RekeyRepository(ctx, dockerClient, repository, newPassword, currentPasswords...)
		if err != nil {
			errs := []error{err}
			var failedRollbackErrs []error
			for _, candidate := range currentPasswords {
				if candidate == "" || candidate == newPassword {
					continue
				}
				_, rollbackErr := e.RekeyRepository(context.WithoutCancel(ctx), dockerClient, repository, candidate, newPassword)
				if rollbackErr == nil {
					failedRollbackErrs = nil
					break
				}
				failedRollbackErrs = append(failedRollbackErrs, fmt.Errorf("failed to restore the previous key on backup repository %s: %w", repository.ID, rollbackErr))
			}
			errs = append(errs, failedRollbackErrs...)
			for _, done := range changed {
				if _, rollbackErr := e.RekeyRepository(context.WithoutCancel(ctx), dockerClient, done.repository, done.previous, newPassword); rollbackErr != nil {
					errs = append(errs, fmt.Errorf("failed to restore the previous key on backup repository %s: %w", done.repository.ID, rollbackErr))
				}
			}
			return errors.Join(errs...)
		}
		if previous != "" {
			changed = append(changed, rekeyed{
				repository: repository,
				previous:   previous,
			})
		}
	}
	return nil
}

func (e *Engine) Replicate(ctx context.Context, dockerClient *mobyClient.Client, from Repository, fromSnapshotID string, to Repository, password, label string, tags ...string) (Snapshot, error) {
	temporaryVolume := "arcane-rustic-copy-" + uuid.New().String()
	if _, err := dockerClient.VolumeCreate(ctx, mobyClient.VolumeCreateOptions{Name: temporaryVolume, Labels: volumes.Labels()}); err != nil {
		return Snapshot{}, fmt.Errorf("failed to create temporary Rustic copy volume: %w", err)
	}
	defer func() {
		_, _ = dockerClient.VolumeRemove(context.WithoutCancel(ctx), temporaryVolume, mobyClient.VolumeRemoveOptions{Force: true})
	}()
	if err := e.RestoreSnapshot(ctx, dockerClient, from, password, fromSnapshotID, mobyMount.Mount{
		Type:   mobyMount.TypeVolume,
		Source: temporaryVolume,
		Target: "/volume",
	}, RestoreOptions{DeleteExtra: true}); err != nil {
		return Snapshot{}, fmt.Errorf("failed to load Rustic snapshot for replication: %w", err)
	}
	snapshot, err := e.CreateSnapshot(ctx, dockerClient, to, password, label, RootSnapshotInput(mobyMount.Mount{
		Type:     mobyMount.TypeVolume,
		Source:   temporaryVolume,
		Target:   "/volume",
		ReadOnly: true,
	}, tags...))
	if err != nil {
		return Snapshot{}, fmt.Errorf("failed to replicate Rustic snapshot: %w", err)
	}
	return snapshot, nil
}

func (e *Engine) run(ctx context.Context, dockerClient *mobyClient.Client, repository Repository, password string, command []string, extraMounts ...mobyMount.Mount) (string, error) {
	_, unlock, err := e.lockRepository(ctx, repository.ID, true)
	if err != nil {
		return "", err
	}
	defer unlock()
	return e.runContainer(ctx, dockerClient, repository, password, command, extraMounts...)
}

func (e *Engine) runContainer(ctx context.Context, dockerClient *mobyClient.Client, repository Repository, password string, command []string, extraMounts ...mobyMount.Mount) (string, error) {
	image := e.settings.GetSettingsConfig().RusticImage()
	if _, err := dockerClient.ImageInspect(ctx, image.Reference()); err != nil || image.AlwaysPull {
		if pullErr := e.imageService.PullImage(ctx, image.Reference(), io.Discard, types.SystemUser, nil); pullErr != nil {
			if err != nil {
				return "", fmt.Errorf("failed to pull the Rustic image: %w", pullErr)
			}
			slog.WarnContext(ctx, "failed to pull the Rustic image, using the local one", "image", image.Reference(), "error", pullErr)
		}
	}
	arcane, inspectErr := selfcontainer.InspectCurrentArcaneContainer(ctx, dockerClient)
	if inspectErr != nil || kit.FromPtr(arcane).ID == "" {
		slog.DebugContext(ctx, "backup engine: running Rustic on the default network", "error", inspectErr)
	}
	trust, err := rustic.TrustMounts(ctx, dockerClient, dataDirectory, kit.FromPtr(arcane).Mounts)
	if err != nil {
		return "", err
	}
	networkMode := mobyContainer.NetworkMode(kit.Ternary(kit.FromPtr(arcane).ID == "", "", "container:"+kit.FromPtr(arcane).ID))
	var extraNetworks []string
	// Podman rejects joining a pod member's namespace from outside the pod, so Rustic joins the pod's networks instead.
	// Sharing with a non-pod container (a VPN sidecar) keeps the shared namespace and its routes.
	if kit.FromPtr(kit.FromPtr(arcane).HostConfig).NetworkMode.IsContainer() && inPodmanPod(ctx, dockerClient.DaemonHost(), arcane.ID) {
		networkMode = mobyContainer.NetworkMode(docker.SelectAutoNetworkMode(arcane))
		extraNetworks = slices.DeleteFunc(slices.Sorted(maps.Keys(kit.FromPtr(arcane.NetworkSettings).Networks)), func(name string) bool {
			return docker.IsDefaultNetwork(name) || name == string(networkMode)
		})
	}
	return rustic.Run(
		ctx,
		dockerClient,
		image.Reference(),
		password,
		command,
		repository.Environment,
		slices.Concat(repository.Mounts, extraMounts, trust),
		networkMode,
		extraNetworks...,
	)
}

// inPodmanPod reports false on Docker, where the libpod API does not exist.
func inPodmanPod(ctx context.Context, host, containerID string) bool {
	client, err := podman.NewClient(host)
	if err != nil {
		return false
	}
	containers, err := client.ContainerList(ctx, nil, nil)
	if err != nil {
		slog.DebugContext(ctx, "backup engine: pod membership unavailable", "error", err)
		return false
	}
	return slices.ContainsFunc(containers, func(item types.PodmanContainer) bool {
		return item.ID == containerID && item.Pod != ""
	})
}

func ValidateRecoveryKey(key string) error {
	if !RecoveryKeyFormat.MatchString(strings.TrimSpace(key)) {
		return common.Classify(common.ErrValidation, &types.FieldError{Field: "recoveryKey", Err: errors.New("enter the generated recovery key (8 groups of 6 characters)")})
	}
	return nil
}

func GenerateRecoveryKey() (string, error) {
	raw := make([]byte, 30)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("failed to generate recovery key: %w", err)
	}
	return formatRecoveryKey(raw), nil
}

func EnvironmentRecoveryKey(recoveryKey, environmentID string) string {
	mac := hmac.New(sha256.New, []byte(strings.TrimSpace(recoveryKey)))
	mac.Write([]byte("arcane-environment-recovery:" + environmentID))
	return formatRecoveryKey(mac.Sum(nil)[:30])
}

func formatRecoveryKey(raw []byte) string {
	encoded := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(raw)
	groups := make([]string, 0, len(encoded)/6)
	for i := 0; i < len(encoded); i += 6 {
		groups = append(groups, encoded[i:i+6])
	}
	return strings.Join(groups, "-")
}

func NewRecoveryKeyStore(db *database.DB) *RecoveryKeyStore {
	return &RecoveryKeyStore{db: db}
}

func (s *RecoveryKeyStore) Configured(ctx context.Context) (bool, error) {
	var count int64
	if err := s.db.WithContext(ctx).Model(&SystemBackupRecoveryConfig{}).
		Where("id = ? AND encrypted_recovery_key <> ''", RecoveryKeyConfigID).Count(&count).Error; err != nil {
		return false, fmt.Errorf("failed to load recovery key status: %w", err)
	}
	return count > 0, nil
}

func (s *RecoveryKeyStore) Delete(ctx context.Context, id string) error {
	if err := s.db.WithContext(ctx).Where("id = ?", id).Delete(&SystemBackupRecoveryConfig{}).Error; err != nil {
		return fmt.Errorf("failed to delete recovery key: %w", err)
	}
	return nil
}

func (s *RecoveryKeyStore) Get(ctx context.Context, id string) (string, error) {
	var config SystemBackupRecoveryConfig
	if err := s.db.WithContext(ctx).Where("id = ? AND encrypted_recovery_key <> ''", id).First(&config).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "", ErrRecoveryKeyNotConfigured
		}
		return "", fmt.Errorf("failed to load recovery key: %w", err)
	}
	key, err := crypto.Decrypt(config.EncryptedRecoveryKey)
	if err != nil {
		return "", fmt.Errorf("failed to decrypt recovery key: %w", err)
	}
	return key, nil
}

func (s *RecoveryKeyStore) Set(ctx context.Context, id, recoveryKey string) error {
	if err := ValidateRecoveryKey(recoveryKey); err != nil {
		return err
	}
	encrypted, err := crypto.Encrypt(recoveryKey)
	if err != nil {
		return fmt.Errorf("failed to encrypt recovery key: %w", err)
	}
	if saveErr := s.db.WithContext(ctx).Save(&SystemBackupRecoveryConfig{BaseModel: database.BaseModel{ID: id}, EncryptedRecoveryKey: encrypted}).Error; saveErr != nil {
		return fmt.Errorf("failed to save recovery key: %w", saveErr)
	}
	return nil
}

func AcceptedTarget(backupID string) types.TargetOutcome {
	data, _ := json.Marshal(struct {
		BackupID string `json:"backupId"`
	}{BackupID: backupID})
	return types.TargetOutcome{
		ResourceType: "backup",
		ID:           "accepted:" + backupID,
		Status:       types.RunStatusQueued,
		RecoveryData: data,
	}
}

func AcceptedBackupID(run types.SchedulerRun) string {
	index := slices.IndexFunc(run.Outcome.Targets, func(target types.TargetOutcome) bool {
		return strings.HasPrefix(target.ID, "accepted:")
	})
	if index < 0 {
		return ""
	}
	return strings.TrimPrefix(run.Outcome.Targets[index].ID, "accepted:")
}

func (e *Engine) lockRepository(ctx context.Context, id string, wait bool) (context.Context, func(), error) {
	if strings.TrimSpace(id) == "" {
		return nil, nil, errors.New("backup repository ID is required")
	}
	if ctx.Value(heldRepository{engine: e, id: id}) != nil {
		return ctx, func() {}, nil
	}
	e.mu.Lock()
	lock := e.repositories[id]
	if lock == nil {
		lock = make(chan struct{}, 1)
		e.repositories[id] = lock
	}
	e.mu.Unlock()
	select {
	case lock <- struct{}{}:
	default:
		if !wait {
			return nil, nil, ErrRepositoryBusy
		}
		select {
		case lock <- struct{}{}:
		case <-ctx.Done():
			return nil, nil, ctx.Err()
		}
	}
	if err := ctx.Err(); err != nil {
		<-lock
		return nil, nil, err
	}
	return context.WithValue(ctx, heldRepository{engine: e, id: id}, true), sync.OnceFunc(func() { <-lock }), nil
}

func (e *Engine) HoldRepository(ctx context.Context, id string) (context.Context, func(), error) {
	return e.lockRepository(ctx, id, true)
}

func (e *Engine) TryHoldRepository(ctx context.Context, id string) (context.Context, func(), error) {
	return e.lockRepository(ctx, id, false)
}

func ValidatePolicyUpdate(ctx context.Context, domain string, update types.UpdateBackupPolicy, s3Service *destinationInternal.RemoteDestinationService) (types.UpdateBackupPolicy, error) {
	normalized, err := schedule.Normalize(update.Schedule, domain+" backup")
	if err != nil {
		return update, common.Classify(common.ErrValidation, &types.FieldError{Field: "schedule", Err: err})
	}
	if update.RetentionCount < 0 || update.RetentionCount > 3650 {
		return update, errors.New("retentionCount must be between 0 and 3650")
	}
	if !update.LocalEnabled && !update.S3Enabled {
		return update, fmt.Errorf("select at least one %s backup destination", domain)
	}
	if update.S3Enabled && strings.TrimSpace(update.S3DestinationID) == "" {
		return update, fmt.Errorf("select a remote destination for %s backups", domain)
	}
	if update.S3Enabled {
		if _, configurationErr := s3Service.Configuration(ctx, update.S3DestinationID); configurationErr != nil {
			return update, fmt.Errorf("select a valid remote destination for %s backups", domain)
		}
	}
	return types.UpdateBackupPolicy{
		ID:              update.ID,
		Enabled:         update.Enabled,
		Schedule:        normalized,
		RetentionCount:  update.RetentionCount,
		StopContainers:  update.StopContainers,
		LocalEnabled:    update.LocalEnabled,
		S3Enabled:       update.S3Enabled,
		S3DestinationID: kit.Ternary(update.S3Enabled, update.S3DestinationID, ""),
	}, nil
}

func RemoteSnapshotChecker(ctx context.Context, destinations *destinationInternal.RemoteDestinationService) func(destinationID, root, snapshotID string) *bool {
	checked := make(map[string]*types.BackupRepositoryObservation)
	deadline := time.Now().Add(10 * time.Second)
	return func(destinationID, root, snapshotID string) *bool {
		if root == "" || destinationID == "" || snapshotID == "" {
			return nil
		}
		repositoryKey := destinationID + ":" + root
		if listed := checked[repositoryKey]; listed != nil {
			return new(slices.Contains(listed.Snapshots, snapshotID))
		}
		key := repositoryKey + ":" + snapshotID
		observation, seen := checked[key]
		if !seen {
			checked[key] = nil
			checkCtx, cancel := context.WithDeadline(ctx, deadline)
			defer cancel()
			configuration, err := destinations.Configuration(checkCtx, destinationID)
			if err != nil {
				return nil
			}
			result, err := remotestore.CheckRepository(checkCtx, configuration, root, snapshotID)
			if err != nil {
				return nil
			}
			observation = &result
			checked[key] = observation
			if result.Snapshots != nil {
				checked[repositoryKey] = observation
			}
		}
		if observation == nil {
			return nil
		}
		return new(observation.Available && observation.SnapshotAvailable)
	}
}

func CheckRemoteReachable(ctx context.Context, destinations *destinationInternal.RemoteDestinationService, destinationID string) error {
	configuration, err := destinations.Configuration(ctx, destinationID)
	if err != nil {
		return err
	}
	return remotestore.CheckReachable(ctx, configuration)
}

func CheckRemoteRepository(ctx context.Context, destinations *destinationInternal.RemoteDestinationService, destinationID, root string) (types.BackupRepositoryObservation, error) {
	configuration, err := destinations.Configuration(ctx, destinationID)
	if err != nil {
		return types.BackupRepositoryObservation{}, err
	}
	checkCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return remotestore.CheckRepository(checkCtx, configuration, root, "")
}

func DisableMissingRemote(remoteErr error, localEnabled bool, s3Enabled, enabled *bool, save func(field string) (bool, error)) (bool, error) {
	if !errors.Is(remoteErr, ErrRemoteRepositoryMissing) {
		return false, nil
	}
	saved, err := save(kit.Ternary(localEnabled, "s3_enabled", "enabled"))
	if err != nil || !saved {
		return false, err
	}
	*kit.Ternary(localEnabled, s3Enabled, enabled) = false
	return true, nil
}

func NewPolicies(db *database.DB) *Policies { return &Policies{db: db} }

func (p *Policies) List(ctx context.Context, kind, subjectID string) ([]Policy, error) {
	var policies []Policy
	if err := p.db.WithContext(ctx).Where("subject_kind = ? AND subject_id = ?", kind, subjectID).Order("created_at ASC").Find(&policies).Error; err != nil {
		return nil, fmt.Errorf("failed to load %s backup policies: %w", kind, err)
	}
	return policies, nil
}

func (p *Policies) Reconcile[U any](ctx context.Context, r PolicyReconciliation[U], updates []U) error {
	p.Lock()
	defer p.Unlock()
	existing, err := p.List(ctx, r.Kind, r.SubjectID)
	if err != nil {
		return err
	}
	byID := make(map[string]Policy, len(existing))
	for _, policy := range existing {
		byID[policy.ID] = policy
	}
	policies := make([]Policy, 0, len(updates))
	kept := make(map[string]struct{}, len(updates))
	for _, update := range updates {
		policy := Policy{SubjectKind: r.Kind, SubjectID: r.SubjectID}
		if updateID := r.UpdateID(update); updateID != "" {
			var ok bool
			policy, ok = byID[updateID]
			if !ok {
				if !r.AllowCreateWithID {
					return common.Classify(common.ErrValidation, fmt.Errorf("%s backup policy not found", r.Domain))
				}
				policy = Policy{BaseModel: database.BaseModel{ID: updateID}, SubjectKind: r.Kind, SubjectID: r.SubjectID}
			}
			if _, duplicate := kept[updateID]; duplicate {
				return common.Classify(common.ErrValidation, fmt.Errorf("duplicate %s backup policy", r.Domain))
			}
		}
		if buildErr := r.Build(ctx, &policy, update); buildErr != nil {
			return buildErr
		}
		if policy.ID != "" {
			kept[policy.ID] = struct{}{}
		}
		policies = append(policies, policy)
	}
	removed := slices.DeleteFunc(existing, func(policy Policy) bool {
		_, ok := kept[policy.ID]
		return ok
	})

	persistErr := p.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for i := range policies {
			if saveErr := tx.Save(&policies[i]).Error; saveErr != nil {
				return saveErr
			}
		}
		if len(removed) == 0 {
			return nil
		}
		return tx.Delete(&removed).Error
	})
	if persistErr != nil {
		return fmt.Errorf("failed to save %s backup policies: %w", r.Domain, persistErr)
	}
	for i := range removed {
		r.Unregister(ctx, removed[i].ID)
	}
	for i := range policies {
		r.Reschedule(ctx, &policies[i])
	}
	return nil
}

func (p *Policies) Get(ctx context.Context, kind, subjectID, id string) (*Policy, error) {
	return p.first(ctx, p.db.Where("id = ? AND subject_kind = ? AND subject_id = ?", id, kind, subjectID))
}

func (p *Policies) Enabled(ctx context.Context, id string) (*Policy, error) {
	return p.first(ctx, p.db.Where("id = ? AND enabled = ?", id, true))
}

func (p *Policies) first(ctx context.Context, query *gorm.DB) (*Policy, error) {
	var policy Policy
	err := query.WithContext(ctx).First(&policy).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to load backup policy: %w", err)
	}
	return &policy, nil
}

func (p *Policies) AllEnabled(ctx context.Context, kind string) ([]Policy, error) {
	var policies []Policy
	if err := p.db.WithContext(ctx).Where("subject_kind = ? AND enabled = ?", kind, true).Find(&policies).Error; err != nil {
		return nil, fmt.Errorf("failed to load %s backup policies: %w", kind, err)
	}
	return policies, nil
}

func (p *Policies) HasEnabled(ctx context.Context, kind, subjectID string) (bool, error) {
	var count int64
	if err := p.db.WithContext(ctx).Model(&Policy{}).Where("subject_kind = ? AND subject_id = ? AND enabled = ?", kind, subjectID, true).
		Count(&count).Error; err != nil {
		return false, fmt.Errorf("failed to load %s backup policies: %w", kind, err)
	}
	return count > 0, nil
}

func (p *Policies) IDs(ctx context.Context, kind string) ([]string, error) {
	var ids []string
	if err := p.db.WithContext(ctx).Model(&Policy{}).Where("subject_kind = ?", kind).Pluck("id", &ids).Error; err != nil {
		return nil, fmt.Errorf("failed to load %s backup policy IDs: %w", kind, err)
	}
	return ids, nil
}

func (p *Policies) Subjects(ctx context.Context, kind string) ([]string, error) {
	var subjects []string
	if err := p.db.WithContext(ctx).Model(&Policy{}).Where("subject_kind = ? AND subject_id <> ''", kind).Distinct().Pluck("subject_id", &subjects).Error; err != nil {
		return nil, fmt.Errorf("failed to load %s backup policy subjects: %w", kind, err)
	}
	return subjects, nil
}

func (p *Policies) Remove(ctx context.Context, kind, subjectID string) ([]Policy, error) {
	p.Lock()
	defer p.Unlock()
	policies, err := p.List(ctx, kind, subjectID)
	if err != nil || len(policies) == 0 {
		return nil, err
	}
	if deleteErr := p.db.WithContext(ctx).Where("subject_kind = ? AND subject_id = ?", kind, subjectID).Delete(&Policy{}).Error; deleteErr != nil {
		return policies, fmt.Errorf("failed to delete %s backup policies: %w", kind, deleteErr)
	}
	return policies, nil
}

func (p *Policies) Rename(tx *gorm.DB, kind, oldID, newID string) error {
	return tx.Model(&Policy{}).Where("subject_kind = ? AND subject_id = ?", kind, oldID).Update("subject_id", newID).Error
}

func (p *Policies) DisableRemote(ctx context.Context, policy *Policy, field string) (bool, error) {
	result := p.db.WithContext(ctx).Model(&Policy{}).
		Where("id = ? AND s3_destination_id = ? AND enabled = ? AND s3_enabled = ? AND local_enabled = ?", policy.ID, policy.S3DestinationID, true, true, policy.LocalEnabled).
		Update(field, false)
	return result.Error == nil && result.RowsAffected > 0, result.Error
}

// ObserveRemote checks this instance's S3 repository without mutating a shared policy.
func (p *Policies) ObserveRemote(ctx context.Context, policy *Policy, check RemoteCheck) (bool, error) {
	if !policy.S3Enabled {
		return false, nil
	}
	remote := ScheduledRemoteRequest{
		DestinationID: policy.S3DestinationID,
		Root:          check.Root,
		Tables:        check.Tables,
	}
	if check.Root == "" {
		remote = ScheduledRemoteRequest{
			DestinationID: policy.S3DestinationID,
			Root:          path.Join(VolumeRoot, check.Settings.GetSettingsConfig().InstanceID.Value),
			Tables:        VolumeRepositoryTables,
		}
	}
	err := CheckScheduledRemote(ctx, p.db, check.RemoteDestinations, remote)
	if !errors.Is(err, ErrRemoteRepositoryMissing) {
		return false, err
	}
	policy.S3Enabled = false
	if !policy.LocalEnabled {
		return true, ErrRemoteOnlyDisabled
	}
	return true, nil
}

func (p *Policies) CheckRemote(ctx context.Context, policy *Policy, check RemoteCheck) (bool, error) {
	var remoteErr error
	if policy.S3Enabled {
		remote := ScheduledRemoteRequest{
			DestinationID: policy.S3DestinationID,
			Root:          check.Root,
			Tables:        check.Tables,
		}
		if check.Root == "" {
			remote = ScheduledRemoteRequest{
				DestinationID: policy.S3DestinationID,
				Root:          path.Join(VolumeRoot, check.Settings.GetSettingsConfig().InstanceID.Value),
				Tables:        VolumeRepositoryTables,
			}
		}
		remoteErr = CheckScheduledRemote(ctx, p.db, check.RemoteDestinations, remote)
	}
	disabled, err := DisableMissingRemote(remoteErr, policy.LocalEnabled, &policy.S3Enabled, &policy.Enabled, func(field string) (bool, error) {
		return p.DisableRemote(ctx, policy, field)
	})
	switch {
	case err != nil:
		return false, err
	case !disabled && errors.Is(remoteErr, ErrRemoteRepositoryMissing):
		current, getErr := p.Get(ctx, policy.SubjectKind, policy.SubjectID, policy.ID)
		if getErr != nil || current == nil || current.S3Enabled {
			return false, cmp.Or(getErr, remoteErr)
		}
		*policy = *current
		return false, nil
	case !disabled:
		return false, nil
	}
	check.Reschedule(ctx, policy)
	if !policy.LocalEnabled {
		return true, ErrRemoteOnlyDisabled
	}
	return true, nil
}

func (p *Policies) Schedule(policyID, fallback string) func(context.Context) string {
	return func(ctx context.Context) string {
		var policy Policy
		if err := p.db.WithContext(ctx).Where("id = ?", policyID).First(&policy).Error; err != nil {
			return fallback
		}
		return policy.Schedule
	}
}

func CheckScheduledRemote(ctx context.Context, db *database.DB, destinations *destinationInternal.RemoteDestinationService, req ScheduledRemoteRequest) error {
	result, err := CheckRemoteRepository(ctx, destinations, req.DestinationID, req.Root)
	if err != nil || result.Available {
		return err
	}
	if result.Reason == s3.RepositoryReasonMissingRepository {
		var retained int64
		for _, table := range req.Tables {
			var count int64
			query := db.WithContext(ctx).Table(table).Where("s3_destination_id = ? AND COALESCE(remote_snapshot_id, '') <> ''", req.DestinationID)
			if slices.Contains(VolumeRepositoryTables, table) {
				query = query.Where("COALESCE(remote_instance_id, '') = ''")
			}
			if countRetainedSnapshotsErr := query.Count(&count).Error; countRetainedSnapshotsErr != nil {
				return countRetainedSnapshotsErr
			}
			retained += count
		}
		if retained == 0 {
			return nil
		}
	}
	return fmt.Errorf("%w: %s", ErrRemoteRepositoryMissing, result.Reason)
}

func ExpiredRunIDs(ctx context.Context, db *database.DB, table, policyID string, keep int) ([]string, error) {
	var expired []string
	for _, status := range []string{"succeeded", "failed"} {
		var ids []string
		if err := db.WithContext(ctx).
			Table(table).
			Where(
				"policy_id = ? AND status = ? AND (COALESCE(local_snapshot_id, '') <> '' OR COALESCE(remote_snapshot_id, '') <> '')",
				policyID,
				status,
			).
			Order("created_at DESC").
			Offset(keep).
			Pluck("id", &ids).Error; err != nil {
			return nil, err
		}
		expired = append(expired, ids...)
	}
	var offsite []string
	if err := db.WithContext(ctx).
		Table(table).
		Where("policy_id = ? AND COALESCE(remote_snapshot_id, '') <> ''", policyID).
		Order("created_at DESC").
		Limit(keep).
		Pluck("id", &offsite).Error; err != nil {
		return nil, err
	}
	return slices.DeleteFunc(expired, func(id string) bool { return slices.Contains(offsite, id) }), nil
}

// ExpiredUnmanagedRunIDs updates orphan marks and returns a random batch of expired runs, so runs that keep failing to
// delete cannot hold back the rest.
func ExpiredUnmanagedRunIDs(ctx context.Context, db *database.DB, table string, orphanedIDs []string, sweep types.UnmanagedBackupSweep) ([]string, error) {
	cutoff := sweep.Now.Add(-sweep.Retention)
	var expired []string
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var stamped []string
		if err := tx.Table(table).Where("orphaned_at IS NOT NULL").Pluck("id", &stamped).Error; err != nil {
			return fmt.Errorf("load backup orphan marks: %w", err)
		}
		orphaned := make(map[string]struct{}, len(orphanedIDs))
		for _, id := range orphanedIDs {
			orphaned[id] = struct{}{}
		}
		var managed []string
		for _, id := range stamped {
			if _, ok := orphaned[id]; ok {
				delete(orphaned, id)
				continue
			}
			managed = append(managed, id)
		}
		for batch := range slices.Chunk(managed, DeletionBatchSize) {
			if err := tx.Table(table).Where("id IN ?", batch).Update("orphaned_at", nil).Error; err != nil {
				return fmt.Errorf("clear backup orphan marks: %w", err)
			}
		}
		for batch := range slices.Chunk(slices.Collect(maps.Keys(orphaned)), DeletionBatchSize) {
			if err := tx.Table(table).Where("id IN ?", batch).Update("orphaned_at", sweep.Now).Error; err != nil {
				return fmt.Errorf("mark orphaned backups: %w", err)
			}
		}
		query := tx.Table(table).
			Where("status <> ?", "running").
			Where(tx.Where("trigger IN ? AND created_at < ?", []string{types.SystemBackupTriggerSafety, types.SystemBackupTriggerManager}, cutoff).Or("orphaned_at < ?", cutoff))
		if len(sweep.Within) > 0 {
			query = query.Where("id IN ?", sweep.Within)
		}
		return query.Order("RANDOM()").Limit(DeletionBatchSize).Pluck("id", &expired).Error
	})
	return expired, err
}

func Destination(opts DestinationOptions) types.VolumeBackupDestination {
	switch {
	case opts.Local && opts.Remote:
		return types.VolumeBackupDestinationLocalS3
	case opts.Remote:
		return types.VolumeBackupDestinationS3
	default:
		return types.VolumeBackupDestinationLocal
	}
}

func ResolveDestination(ctx context.Context, req DestinationRequest) (DestinationOptions, string, error) {
	selected := req.Default
	switch types.VolumeBackupDestination(req.Destination) {
	case "":
	case types.VolumeBackupDestinationLocal:
		selected = DestinationOptions{Local: true, Remote: false}
	case types.VolumeBackupDestinationS3:
		selected = DestinationOptions{Local: false, Remote: true}
	case types.VolumeBackupDestinationLocalS3:
		selected = DestinationOptions{Local: true, Remote: true}
	default:
		return DestinationOptions{}, "", common.Classify(req.Class, fmt.Errorf("invalid %s backup destination", req.Domain))
	}
	if !selected.Local && !selected.Remote {
		return DestinationOptions{}, "", common.Classify(req.Class, fmt.Errorf("select at least one %s backup destination", req.Domain))
	}
	if !selected.Remote {
		return selected, "", nil
	}
	s3DestinationID := strings.TrimSpace(req.S3DestinationID)
	if s3DestinationID == "" {
		return DestinationOptions{}, "", common.Classify(req.Class, fmt.Errorf("select a remote destination for the %s backup", req.Domain))
	}
	if _, err := req.RemoteDestinations.Configuration(ctx, s3DestinationID); err != nil {
		return DestinationOptions{}, "", fmt.Errorf("load remote destination: %w", err)
	}
	return selected, s3DestinationID, nil
}

func HandedBack(ctx context.Context) bool {
	_, resumable := jobcontext.Run(ctx)
	return resumable && errors.Is(context.Cause(ctx), context.Canceled)
}

func SettleFailure(ctx context.Context, err error, fail func(ctx context.Context, message string) error) error {
	if err == nil || HandedBack(ctx) || (ctx.Err() == nil && errors.Is(err, actor.ErrJobRejected)) || errors.Is(err, ErrBackupSettled) {
		return err
	}
	return errors.Join(err, fail(context.WithoutCancel(ctx), err.Error()))
}

func FailStoppedRun(ctx context.Context, fail func(ctx context.Context, message string) error) error {
	if err := fail(ctx, "Backup was interrupted while its containers were stopped"); err != nil {
		return err
	}
	return ErrBackupSettled
}

func (w RunWatch) Watch(ctx context.Context, backupID, instanceID string) {
	outcome, err := w.Flow.Wait(ctx, w.Workflow, instanceID)
	if err != nil || outcome.Status == types.RunStatusSucceeded {
		return
	}
	if failErr := w.Fail(ctx, backupID, cmp.Or(outcome.Message, "Backup did not run")); failErr != nil {
		slog.WarnContext(ctx, "Failed to close a backup whose workflow ended early", "backupId", backupID, "error", failErr)
	}
}

func (w RunWatch) WatchAccepted(ctx context.Context) error {
	standalone, err := w.Flow.Standalone(ctx)
	if err != nil {
		return err
	}
	for _, run := range standalone {
		if backupID := AcceptedBackupID(run); backupID != "" && run.JobID == w.Workflow.Francis().Name() {
			go w.Watch(context.WithoutCancel(ctx), backupID, run.ID)
		}
	}
	return nil
}

func NewVolumeRepository(deps VolumeRepositoryDependencies) *VolumeRepository {
	return &VolumeRepository{deps: deps, legacyPassword: kit.SHA256Hex(legacyVolumePasswordSalt + cmp.Or(deps.EncryptionKey, legacyEncryptionKey))}
}

func (r *VolumeRepository) StorageMount(ctx context.Context, dockerClient *mobyClient.Client, target string, readOnly bool) (mobyMount.Mount, error) {
	inspect, err := selfcontainer.InspectCurrentArcaneContainer(ctx, dockerClient)
	if err != nil {
		slog.WarnContext(ctx, "backup: failed to inspect arcane container for backup mount resolution, falling back to named volume", "error", err.Error())
	} else if mirrored := storageMountFromMounts(ctx, inspect.Mounts, target, readOnly); mirrored != nil {
		return *mirrored, nil
	}
	if _, inspectErr := r.deps.Docker.Call(ctx, dockerInternal.TimeoutDockerAPI, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.VolumeInspectResult, error) {
		return dockerClient.VolumeInspect(ctx, r.deps.BackupVolumeName, mobyClient.VolumeInspectOptions{})
	}); inspectErr != nil {
		if _, createErr := r.deps.Docker.Call(ctx, dockerInternal.TimeoutDockerAPI, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.VolumeCreateResult, error) {
			return dockerClient.VolumeCreate(ctx, mobyClient.VolumeCreateOptions{
				Name:   r.deps.BackupVolumeName,
				Labels: map[string]string{selfcontainer.InternalResourceLabel: "true"},
			})
		}); createErr != nil {
			return mobyMount.Mount{}, fmt.Errorf("failed to create backup volume: %w", createErr)
		}
	}
	return mobyMount.Mount{Type: mobyMount.TypeVolume, Source: r.deps.BackupVolumeName, Target: target, ReadOnly: readOnly}, nil
}

func (r *VolumeRepository) StorageVolume(ctx context.Context) string {
	inspect, err := r.deps.Docker.Call(ctx, dockerInternal.TimeoutDockerAPI, selfcontainer.InspectCurrentArcaneContainer)
	if err == nil {
		if mirrored := docker.MountForDestination(volumes.LinuxMounts(inspect.Mounts), "/backups", "/backups"); mirrored != nil {
			if mirrored.Type != mobyMount.TypeVolume {
				return ""
			}
			return mirrored.Source
		}
	}
	return r.deps.BackupVolumeName
}

func storageMountFromMounts(ctx context.Context, mounts []mobyContainer.MountPoint, target string, readOnly bool) *mobyMount.Mount {
	mirroredMount := docker.MountForDestination(volumes.LinuxMounts(mounts), "/backups", target)
	if mirroredMount == nil {
		return nil
	}
	if !readOnly && mirroredMount.ReadOnly {
		slog.WarnContext(ctx, "backup: requested writable backup mount but source is read-only; writes may fail")
	}
	mirroredMount.ReadOnly = readOnly
	return mirroredMount
}

func (r *VolumeRepository) Local(ctx context.Context, dockerClient *mobyClient.Client, opts LocalRepositoryOptions) (Repository, error) {
	storage, err := r.StorageMount(ctx, dockerClient, "/repository", opts.ReadOnly)
	if err != nil {
		return Repository{}, err
	}
	return Repository{
		ID:          localVolumeRepositoryID,
		Environment: []string{"RUSTIC_REPOSITORY=" + volumeRepositoryPath},
		Mounts:      []mobyMount.Mount{storage},
	}, nil
}

func (r *VolumeRepository) LocalInitialized(ctx context.Context, dockerClient *mobyClient.Client) bool {
	inspect, err := selfcontainer.InspectCurrentArcaneContainer(ctx, dockerClient)
	if err != nil || docker.MountForDestination(volumes.LinuxMounts(inspect.Mounts), "/backups", "/backups") == nil {
		return true
	}
	_, err = acfs.Host{}.Stat(
		ctx,
		volumes.ContainerPath(path.Join("/backups", path.Base(volumeRepositoryPath), "config")),
		acfs.StatOptions{
			FollowFinal: true,
		},
	)
	return !errors.Is(err, fs.ErrNotExist)
}

func (r *VolumeRepository) Remote(ctx context.Context, destinationID, instanceID string) (Repository, error) {
	instanceID = cmp.Or(strings.TrimSpace(instanceID), strings.TrimSpace(r.deps.Settings.GetSettingsConfig().InstanceID.Value))
	if instanceID == "" {
		return Repository{}, errors.New("arcane instance ID is unavailable")
	}
	configuration, err := r.deps.RemoteDestinations.Configuration(ctx, destinationID)
	if err != nil {
		return Repository{}, fmt.Errorf("the selected remote backup destination is not configured: %w", err)
	}
	environment, err := configuration.RusticEnvironment(VolumeRoot, instanceID)
	if err != nil {
		return Repository{}, err
	}
	return Repository{
		ID:          "volumes:s3:" + destinationID + ":" + instanceID,
		Environment: environment,
	}, nil
}

func AllRepositories(
	ctx context.Context,
	destinations *destinationInternal.RemoteDestinationService,
	local Repository,
	remote func(ctx context.Context, destinationID string) (Repository, error),
) ([]Repository, error) {
	list, err := destinations.ListAllRemoteDestinations(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to list remote destinations: %w", err)
	}
	repositories := make([]Repository, 1, 1+len(list))
	repositories[0] = local
	for _, destination := range list {
		repo, remoteErr := remote(ctx, destination.ID)
		if remoteErr != nil {
			return nil, remoteErr
		}
		repositories = append(repositories, repo)
	}
	return repositories, nil
}

func (r *VolumeRepository) Repositories(ctx context.Context, dockerClient *mobyClient.Client, opts LocalRepositoryOptions) ([]Repository, error) {
	local, err := r.Local(ctx, dockerClient, opts)
	if err != nil {
		return nil, err
	}
	return AllRepositories(ctx, r.deps.RemoteDestinations, local, func(ctx context.Context, destinationID string) (Repository, error) {
		return r.Remote(ctx, destinationID, "")
	})
}

func (r *VolumeRepository) Password(ctx context.Context, dockerClient *mobyClient.Client, repositories ...Repository) (string, error) {
	key, err := r.deps.RecoveryKeys.Get(ctx, RecoveryKeyConfigID)
	if errors.Is(err, ErrRecoveryKeyNotConfigured) {
		return r.legacyPassword, nil
	}
	if err != nil {
		return "", err
	}
	for _, repository := range repositories {
		if done, _ := r.rekeyed.Load(repository.ID); done == key {
			continue
		}
		if repository.ID == localVolumeRepositoryID {
			writable, localErr := r.Local(ctx, dockerClient, LocalRepositoryOptions{})
			if localErr != nil {
				slog.WarnContext(ctx, "could not open the local volume backup repository for re-keying", "error", localErr.Error())
				continue
			}
			repository = writable
		}
		previous, rekeyErr := r.deps.Engine.RekeyRepository(ctx, dockerClient, repository, key, r.legacyPassword)
		if rekeyErr != nil {
			slog.DebugContext(ctx, "volume backup repository was not re-keyed", "repository", repository.ID, "error", rekeyErr.Error())
			continue
		}
		if previous != "" {
			slog.InfoContext(ctx, "Re-keyed volume backup repository to the recovery key", "repository", repository.ID)
		}
		r.rekeyed.Store(repository.ID, key)
	}
	return key, nil
}

func (r *VolumeRepository) Open(ctx context.Context, dockerClient *mobyClient.Client, repository Repository, opts PasswordOptions) (RepositoryAccess, error) {
	if !opts.ReadOnly {
		key, err := r.Password(ctx, dockerClient, repository)
		return RepositoryAccess{Password: key}, err
	}
	key, err := r.Password(ctx, dockerClient)
	if err != nil || key == r.legacyPassword {
		return RepositoryAccess{Password: key}, err
	}
	snapshots, listErr := r.deps.Engine.ListSnapshots(ctx, dockerClient, repository, key)
	if listErr == nil || errors.Is(listErr, ErrRepositoryMissing) {
		return RepositoryAccess{Password: key, Snapshots: snapshots}, nil
	}
	legacySnapshots, legacyErr := r.deps.Engine.ListSnapshots(ctx, dockerClient, repository, r.legacyPassword)
	if legacyErr != nil {
		return RepositoryAccess{}, listErr
	}
	return RepositoryAccess{Password: r.legacyPassword, Snapshots: legacySnapshots}, nil
}

func (r *VolumeRepository) Rekey(ctx context.Context, previousKey, newKey string) error {
	dockerClient, err := r.deps.Docker.GetClient(ctx)
	if err != nil {
		return err
	}
	repositories, err := r.Repositories(ctx, dockerClient, LocalRepositoryOptions{})
	if err != nil {
		return err
	}
	if rekeyErr := r.deps.Engine.RekeyRepositories(ctx, dockerClient, repositories, newKey, previousKey, r.legacyPassword); rekeyErr != nil {
		return rekeyErr
	}
	for _, repository := range repositories {
		r.rekeyed.Store(repository.ID, newKey)
	}
	return nil
}

func (r *VolumeRepository) HoldLocal(ctx context.Context) (context.Context, func(), error) {
	return r.deps.Engine.HoldRepository(ctx, localVolumeRepositoryID)
}

func (r *VolumeRepository) WriteRunSnapshots(ctx context.Context, dockerClient *mobyClient.Client, run SnapshotRun, write SnapshotWrite) error {
	if run.Local && *run.Snapshots.LocalID == "" {
		local, err := r.Local(ctx, dockerClient, LocalRepositoryOptions{})
		if err != nil {
			return err
		}
		if writeErr := r.writeRunSnapshot(ctx, dockerClient, run, write, local); writeErr != nil {
			return writeErr
		}
	}
	if !run.Remote || *run.Snapshots.RemoteID != "" {
		return nil
	}
	remote, err := r.Remote(ctx, *run.Snapshots.S3DestinationID, "")
	if err != nil {
		return err
	}
	if reachErr := CheckRemoteReachable(ctx, r.deps.RemoteDestinations, *run.Snapshots.S3DestinationID); reachErr != nil {
		return reachErr
	}
	if !run.Local {
		return r.writeRunSnapshot(ctx, dockerClient, run, write, remote)
	}
	local, err := r.Local(ctx, dockerClient, LocalRepositoryOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	return r.writeRunSnapshot(ctx, dockerClient, run, SnapshotWrite{
		Capture: func(ctx context.Context, repository Repository, password string) (Snapshot, error) {
			source, _, findErr := r.deps.Engine.FindRunSnapshot(ctx, dockerClient, local, password, "", *run.Snapshots.LocalID)
			if findErr != nil {
				return Snapshot{}, findErr
			}
			snapshot, replicateErr := r.deps.Engine.Replicate(ctx, dockerClient, local, *run.Snapshots.LocalID, repository, password, run.Label, source.Tags...)
			if replicateErr != nil {
				return Snapshot{}, fmt.Errorf("failed to create remote Rustic snapshot: %w", replicateErr)
			}
			return snapshot, nil
		},
		Save: write.Save,
	}, remote)
}

func (r *VolumeRepository) writeRunSnapshot(ctx context.Context, dockerClient *mobyClient.Client, run SnapshotRun, write SnapshotWrite, repository Repository) error {
	remote := repository.ID != localVolumeRepositoryID
	password, err := r.Password(ctx, dockerClient, repository)
	if err != nil {
		return err
	}
	target := types.TargetOutcome{ResourceType: "backup_destination", ID: run.RunID + ":" + kit.Ternary(remote, "remote", "local"), Status: types.RunStatusRunning}
	if progressErr := jobcontext.Progress(ctx, target); progressErr != nil {
		return progressErr
	}
	snapshot, err := write.Capture(ctx, repository, password)
	if snapshot.ID != "" {
		*kit.Ternary(remote, run.Snapshots.RemoteID, run.Snapshots.LocalID) = snapshot.ID
		*run.Snapshots.Size = kit.Ternary(remote, cmp.Or(*run.Snapshots.Size, snapshot.Size), snapshot.Size)
		err = errors.Join(err, write.Save(ctx))
	}
	if err != nil {
		return err
	}
	target.Status, target.Message = types.RunStatusSucceeded, snapshot.ID
	return jobcontext.Progress(ctx, target)
}

func (r *VolumeRepository) AdoptRunSnapshots(ctx context.Context, dockerClient *mobyClient.Client, run SnapshotRun, previous types.SchedulerRun) error {
	snapshots := run.Snapshots
	var local, remote Repository
	var repositories []Repository
	var err error
	if run.Local {
		if local, err = r.Local(ctx, dockerClient, LocalRepositoryOptions{}); err != nil {
			return err
		}
		repositories = append(repositories, local)
	}
	if run.Remote {
		if remote, err = r.Remote(ctx, *snapshots.S3DestinationID, ""); err != nil {
			return err
		}
		repositories = append(repositories, remote)
	}
	password, err := r.Password(ctx, dockerClient, repositories...)
	if err != nil {
		return err
	}
	attempted := func(destination string) bool {
		return slices.ContainsFunc(previous.Outcome.Targets, func(target types.TargetOutcome) bool { return target.ID == run.RunID+":"+destination })
	}
	if run.Local && (*snapshots.LocalID != "" || attempted("local")) {
		snapshot, found, findErr := r.deps.Engine.FindRunSnapshot(ctx, dockerClient, local, password, run.RunID, *snapshots.LocalID)
		if findErr != nil {
			return findErr
		}
		if found {
			*snapshots.LocalID, *snapshots.Size = snapshot.ID, snapshot.Size
		}
	}
	var remoteSnapshot Snapshot
	if run.Remote && (*snapshots.RemoteID != "" || attempted("remote")) {
		snapshot, found, findErr := r.deps.Engine.FindRunSnapshot(ctx, dockerClient, remote, password, run.RunID, *snapshots.RemoteID)
		if findErr != nil {
			return findErr
		}
		if found {
			*snapshots.RemoteID, *snapshots.Size = snapshot.ID, cmp.Or(*snapshots.Size, snapshot.Size)
			remoteSnapshot = snapshot
		}
	}
	if run.Local && *snapshots.LocalID == "" && *snapshots.RemoteID != "" {
		tags := kit.Ternary(remoteSnapshot.ID != "", remoteSnapshot.Tags, run.Tags)
		snapshot, replicateErr := r.deps.Engine.Replicate(ctx, dockerClient, remote, *snapshots.RemoteID, local, password, run.Label, tags...)
		if replicateErr != nil {
			return replicateErr
		}
		*snapshots.LocalID = snapshot.ID
	}
	return nil
}

func (r *VolumeRepository) ForgetRunSnapshots(ctx context.Context, dockerClient *mobyClient.Client, entries []RunSnapshots, includeRemote bool) error {
	ownInstance := strings.TrimSpace(r.deps.Settings.GetSettingsConfig().InstanceID.Value)
	var localIDs []string
	remoteGroups := make(map[remoteRepositoryKey][]RunSnapshots)
	for _, run := range entries {
		if *run.LocalID != "" {
			localIDs = append(localIDs, *run.LocalID)
		}
		if includeRemote && *run.RemoteID != "" {
			key := remoteRepositoryKey{destinationID: *run.S3DestinationID, instanceID: cmp.Or(strings.TrimSpace(run.RemoteInstanceID), ownInstance)}
			remoteGroups[key] = append(remoteGroups[key], run)
		}
	}
	var forgetErr error
	if len(localIDs) > 0 {
		repository, err := r.Local(ctx, dockerClient, LocalRepositoryOptions{})
		if err == nil {
			err = r.Forget(ctx, dockerClient, repository, localIDs)
		}
		if err != nil {
			forgetErr = fmt.Errorf("failed to delete local Rustic snapshots: %w", err)
		} else {
			for _, run := range entries {
				*run.LocalID = ""
			}
		}
	}
	for key, group := range remoteGroups {
		snapshotIDs := make([]string, len(group))
		for index, run := range group {
			snapshotIDs[index] = *run.RemoteID
		}
		repository, err := r.Remote(ctx, key.destinationID, key.instanceID)
		var observation types.BackupRepositoryObservation
		if err == nil {
			observation, err = CheckRemoteRepository(ctx, r.deps.RemoteDestinations, key.destinationID, path.Join(VolumeRoot, key.instanceID))
		}
		if err == nil && observation.Available {
			err = r.Forget(ctx, dockerClient, repository, snapshotIDs)
		} else if err == nil {
			slog.WarnContext(ctx, "remote repository is missing; dropping remote snapshot references", "destinationId", key.destinationID, "snapshots", len(snapshotIDs))
		}
		if err != nil {
			forgetErr = errors.Join(forgetErr, fmt.Errorf("failed to delete remote Rustic snapshots: %w", err))
			continue
		}
		for _, run := range group {
			*run.RemoteID, *run.S3DestinationID = "", ""
		}
	}
	return forgetErr
}

func (r *VolumeRepository) Forget(ctx context.Context, dockerClient *mobyClient.Client, repository Repository, snapshotIDs []string) error {
	password, err := r.Password(ctx, dockerClient, repository)
	if err != nil {
		return err
	}
	return r.deps.Engine.ForgetSnapshots(ctx, dockerClient, repository, password, snapshotIDs)
}

func (r *VolumeRepository) DescribeRemote(ctx context.Context) func(destinationID, instanceID, snapshotID string) (string, *bool) {
	var destinations map[string]types.RemoteDestination
	loaded := false
	available := RemoteSnapshotChecker(ctx, r.deps.RemoteDestinations)
	ownInstance := strings.TrimSpace(r.deps.Settings.GetSettingsConfig().InstanceID.Value)
	return func(destinationID, instanceID, snapshotID string) (string, *bool) {
		if strings.TrimSpace(destinationID) == "" {
			return "", nil
		}
		if !loaded {
			destinations, loaded = r.deps.RemoteDestinations.DestinationsByID(ctx), true
		}
		root := path.Join(VolumeRoot, cmp.Or(strings.TrimSpace(instanceID), ownInstance))
		return destinations[destinationID].Name, available(destinationID, root, snapshotID)
	}
}

func (c *Containers) StopContainers(ctx context.Context, scope ContainerScope, user types.Actor) ([]mobyContainer.Summary, error) {
	containers, err := c.Docker.Call(ctx, dockerInternal.TimeoutDockerAPI, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ContainerListResult, error) {
		return dockerClient.ContainerList(ctx, mobyClient.ContainerListOptions{})
	})
	if err != nil {
		return nil, fmt.Errorf("failed to list running containers before backup: %w", err)
	}

	eligible := make([]mobyContainer.Summary, 0, len(containers.Items))
	arcaneOwned := make([]mobyContainer.Summary, 0, 2)
	for _, candidate := range containers.Items {
		if labels.IsArcaneContainer(candidate.Labels) {
			arcaneOwned = append(arcaneOwned, candidate)
			continue
		}
		if strings.EqualFold(candidate.Labels[selfcontainer.InternalResourceLabel], "true") {
			continue
		}
		eligible = append(eligible, candidate)
	}
	var selected []string
	for _, volumeName := range scope.Volumes {
		if writers := docker.FilterContainersUsingVolume(arcaneOwned, volumeName); scope.RefuseArcaneWriters && len(writers) > 0 {
			return nil, fmt.Errorf("volume %s is mounted by a running Arcane-managed container; restoring under it would corrupt its data", volumeName)
		}
		selected = append(selected, docker.FilterContainersUsingVolume(eligible, volumeName)...)
	}
	stopped := make([]mobyContainer.Summary, 0, len(selected))
	for _, candidate := range eligible {
		if !slices.Contains(selected, candidate.ID) {
			continue
		}
		if stopErr := c.Stop(ctx, candidate.ID, user); stopErr != nil {
			stillStopped, restartErr := c.StartContainers(context.WithoutCancel(ctx), stopped, user)
			return stillStopped, errors.Join(fmt.Errorf("failed to stop container %s before backup: %w", candidate.ID, stopErr), restartErr)
		}
		stopped = append(stopped, candidate)
	}
	return stopped, nil
}

//nolint:gocognit // recovery retries must reconcile IDs, names, and Compose identities in one bounded loop
func (c *Containers) StartContainers(ctx context.Context, stoppedContainers []mobyContainer.Summary, user types.Actor) ([]mobyContainer.Summary, error) {
	recoveryCtx, cancel := context.WithTimeout(ctx, containerRecoveryTimeout)
	defer cancel()

	remaining := append([]mobyContainer.Summary(nil), stoppedContainers...)
	lastErrors := make(map[string]error, len(stoppedContainers))
	for len(remaining) > 0 {
		currentContainers, listErr := c.Docker.ListContainers(recoveryCtx, true)
		if listErr == nil {
			currentByID := make(map[string]mobyContainer.Summary, len(currentContainers))
			currentByName := make(map[string]mobyContainer.Summary, len(currentContainers))
			for _, current := range currentContainers {
				currentByID[current.ID] = current
				if name := docker.ContainerNameFromNames(current.Names); name != "" {
					currentByName[name] = current
				}
			}

			nextRemaining := make([]mobyContainer.Summary, 0, len(remaining))
			for _, stopped := range remaining {
				current, found := currentByID[stopped.ID]
				if !found {
					name := docker.ContainerNameFromNames(stopped.Names)
					current, found = currentByName[name]
				}
				if !found {
					current, found = projects.FindComposeReplica(currentContainers, stopped.Labels)
				}
				if !found {
					nextRemaining = append(nextRemaining, stopped)
					continue
				}
				if current.State == mobyContainer.StateRunning || current.State == mobyContainer.StateRestarting {
					if current.ID != stopped.ID {
						slog.InfoContext(ctx, "backup: container was replaced during backup and is already running", "previousContainer", stopped.ID, "currentContainer", current.ID)
					}
					continue
				}
				startCtx, cancelStart := context.WithTimeout(ctx, containerRecoveryTimeout)
				startErr := c.Start(startCtx, current.ID, user)
				cancelStart()
				if startErr != nil {
					lastErrors[stopped.ID] = startErr
					nextRemaining = append(nextRemaining, stopped)
					continue
				}
				if current.ID != stopped.ID {
					slog.InfoContext(ctx, "backup: restarted replacement container after backup", "previousContainer", stopped.ID, "currentContainer", current.ID)
				}
			}
			remaining = nextRemaining
		} else {
			for _, stopped := range remaining {
				lastErrors[stopped.ID] = listErr
			}
		}

		if len(remaining) == 0 {
			return nil, nil
		}
		timer := time.NewTimer(containerRecoveryInterval)
		select {
		case <-recoveryCtx.Done():
			timer.Stop()
			var restartErr error
			for _, stopped := range remaining {
				if lastErr := lastErrors[stopped.ID]; lastErr != nil {
					restartErr = errors.Join(restartErr, fmt.Errorf("failed to restart container %s after backup: %w", stopped.ID, lastErr))
				} else {
					restartErr = errors.Join(restartErr, fmt.Errorf("failed to restart container %s after backup: replacement did not appear within %s", stopped.ID, containerRecoveryTimeout))
				}
			}
			return remaining, restartErr
		case <-timer.C:
		}
	}
	return nil, nil
}

func CurrentMounts(ctx context.Context, dockerClient *mobyClient.Client) (mounts []mobyContainer.MountPoint, inContainer bool, err error) {
	if !selfcontainer.RunningInContainer() {
		return nil, false, nil
	}
	inspect, err := selfcontainer.InspectCurrentArcaneContainer(ctx, dockerClient)
	if err != nil {
		return nil, true, fmt.Errorf("failed to inspect Arcane container mounts: %w", err)
	}
	return volumes.LinuxMounts(inspect.Mounts), true, nil
}

func SourceMounts(opts SourceMountOptions) ([]mobyMount.Mount, error) {
	if !opts.InContainer {
		return []mobyMount.Mount{{Type: mobyMount.TypeBind, Source: opts.ContainerPath, Target: opts.Target, ReadOnly: !opts.Writable}}, nil
	}
	primary := docker.MountForSubpath(opts.Mounts, volumes.LinuxPath(opts.ContainerPath), opts.Target)
	if primary == nil {
		return nil, fmt.Errorf("%s must be mounted into the Arcane container from a bind or named volume for backups", opts.ContainerPath)
	}
	nested := docker.NestedMounts(opts.Mounts, volumes.LinuxPath(opts.ContainerPath), opts.Target)
	result := make([]mobyMount.Mount, 0, 1+len(nested))
	for _, resolved := range append([]mobyMount.Mount{*primary}, nested...) {
		if opts.Writable && resolved.ReadOnly {
			return nil, common.Classify(common.ErrValidation, fmt.Errorf("%s, or a mount inside it, is mounted read-only into the Arcane container, so nothing can be restored into it", opts.ContainerPath))
		}
		result = append(result, mobyMount.Mount{ //exhaustruct:enforce
			Type:           resolved.Type,
			Source:         resolved.Source,
			Target:         resolved.Target,
			ReadOnly:       !opts.Writable,
			Consistency:    resolved.Consistency,
			BindOptions:    resolved.BindOptions,
			VolumeOptions:  resolved.VolumeOptions,
			ImageOptions:   resolved.ImageOptions,
			TmpfsOptions:   resolved.TmpfsOptions,
			ClusterOptions: resolved.ClusterOptions,
		})
	}
	return result, nil
}
