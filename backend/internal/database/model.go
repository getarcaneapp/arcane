package database

import (
	"cmp"
	"database/sql"
	"database/sql/driver"
	jsonv1 "encoding/json"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"time"
	"uuid"

	"gorm.io/gorm"

	kit "kit.getarcane.app"

	"getarcane.dev/types/v3"
)

type (
	BaseModel struct {
		CreatedAt time.Time  `json:"createdAt" gorm:"column:created_at" sortable:"true"`
		UpdatedAt *time.Time `json:"updatedAt,omitempty" gorm:"column:updated_at"`
		ID        string     `json:"id" gorm:"primaryKey;type:text"`
	}

	//nolint:recvcheck
	JSON map[string]any

	//nolint:recvcheck
	StringSlice []string

	//nolint:recvcheck
	BoolMap map[string]bool

	//nolint:recvcheck
	StringMap map[string]string

	//nolint:recvcheck
	UserPreferences types.UserPreferences

	LegacyRoles string

	//nolint:recvcheck
	UpgradeJobResults []types.UpgradeJobResult

	//nolint:recvcheck
	ProjectBackupVolumes []types.ProjectBackupVolume

	//nolint:recvcheck
	BackupPolicyOptions struct {
		Volumes         []string                        `json:"volumes"`
		SelectionMode   types.SystemVolumeSelectionMode `json:"selectionMode"`
		EnvironmentIDs  []string                        `json:"environmentIds"`
		ProjectIDs      []string                        `json:"projectIds"`
		VolumeSelection types.SystemVolumeSelectionMode `json:"volumeSelectionMode"`
		ProjectVolumes  []types.GlobalProjectVolume     `json:"projectVolumes"`
		VolumeNames     []string                        `json:"volumeNames"`
		IgnoreAnonymous bool                            `json:"ignoreAnonymous"`
	}
)

func (m *BaseModel) BeforeCreate(_ *gorm.DB) (err error) {
	if m.ID == "" {
		m.ID = uuid.New().String()
	}
	if m.CreatedAt.IsZero() {
		m.CreatedAt = time.Now()
	}
	return nil
}

func (m *BaseModel) BeforeUpdate(_ *gorm.DB) (err error) {
	m.UpdatedAt = new(time.Now())
	return nil
}

func JSONValue(isNil bool, value any) (driver.Value, error) {
	if isNil {
		return nil, nil
	}
	return json.Marshal(value, jsontext.AllowInvalidUTF8(true))
}

func JSONScan[T any](dest *T, value any) error {
	if value == nil || value == "" {
		var zero T
		*dest = zero
		return nil
	}
	switch v := value.(type) {
	case []byte:
		return json.Unmarshal(v, dest)
	case string:
		return json.Unmarshal([]byte(v), dest)
	default:
		return fmt.Errorf("unsupported scan type for %T: %T", *dest, value)
	}
}

func (JSON) GormDataType() string {
	return "text"
}

func (j JSON) Value() (driver.Value, error) {
	return JSONValue(j == nil, j)
}

func (j *JSON) Scan(value any) error {
	return JSONScan(j, value)
}

func JSONFromMap[M ~map[string]V, V any](input M) JSON {
	if len(input) == 0 {
		return nil
	}
	out := make(JSON, len(input))
	for key, value := range input {
		out[key] = value
	}
	return out
}

func (j JSON) ToStringMap() map[string]string {
	if len(j) == 0 {
		return nil
	}
	out := make(map[string]string, len(j))
	for key, value := range j {
		out[key] = fmt.Sprint(value)
	}
	return out
}

func (StringSlice) GormDataType() string {
	return "text"
}

func (s StringSlice) Value() (driver.Value, error) {
	return JSONValue(s == nil, s)
}

func (s *StringSlice) Scan(value any) error {
	return JSONScan(s, value)
}

func (m BoolMap) Value() (driver.Value, error) {
	return JSONValue(m == nil, m)
}

func (m *BoolMap) Scan(value any) error {
	return JSONScan(m, value)
}

func (m StringMap) Value() (driver.Value, error) {
	if m == nil {
		return nil, nil
	}
	out, err := jsonv1.Marshal(m)
	return string(out), err
}

func (m *StringMap) Scan(value any) error {
	return JSONScan(m, value)
}

func (r UpgradeJobResults) Value() (driver.Value, error) {
	return JSONValue(r == nil, r)
}

func (r *UpgradeJobResults) Scan(value any) error {
	return JSONScan(r, value)
}

func (r GitRepository) HasToken() bool {
	return kit.FromPtr(r.Token) != ""
}

func (r GitRepository) HasSshKey() bool {
	return kit.FromPtr(r.SSHKey) != ""
}

func (r GitRepository) HasSigningKey() bool {
	return r.SigningKey != ""
}

func (p UserPreferences) Value() (driver.Value, error) {
	out, err := jsonv1.Marshal(p)
	return string(out), err
}

func (p *UserPreferences) Scan(value any) error {
	var text sql.Null[string]
	if err := text.Scan(value); err != nil {
		return err
	}
	*p = UserPreferences{}
	if text.V == "" {
		return nil
	}
	return jsonv1.Unmarshal([]byte(text.V), p)
}

func (v ProjectBackupVolumes) Value() (driver.Value, error) {
	if v == nil {
		return nil, nil
	}
	out, err := jsonv1.Marshal(v)
	return string(out), err
}

func (v *ProjectBackupVolumes) Scan(value any) error {
	return JSONScan(v, value)
}

func (o BackupPolicyOptions) Value() (driver.Value, error) {
	out, err := jsonv1.Marshal(o)
	return string(out), err
}

func (o *BackupPolicyOptions) Scan(value any) error {
	return JSONScan(o, value)
}

func (r LegacyRoles) Value() (driver.Value, error) {
	return cmp.Or(string(r), "[]"), nil
}

func (u *User) Actor() *types.Actor {
	if u == nil {
		return nil
	}
	return &types.Actor{ID: u.ID, Username: u.Username, DisplayName: u.DisplayName, Preferences: types.UserPreferences(u.Preferences)}
}

func (u ImageUpdate) IsDigestUpdate() bool {
	return u.UpdateType == "digest"
}

func (u ImageUpdate) IsTagUpdate() bool {
	return u.UpdateType == "tag"
}

func (u ImageUpdate) UpdateInfo() *types.ImageUpdateInfo {
	return &types.ImageUpdateInfo{ //exhaustruct:enforce
		HasUpdate:      u.HasUpdate,
		Blocked:        u.HasUpdate && kit.FromPtr(u.BlockedReason) != "",
		UpdateType:     u.UpdateType,
		CurrentVersion: u.CurrentVersion,
		LatestVersion:  kit.FromPtr(u.LatestVersion),
		CurrentDigest:  kit.FromPtr(u.CurrentDigest),
		LatestDigest:   kit.FromPtr(u.LatestDigest),
		CurrentCreated: u.CurrentCreated,
		LatestCreated:  u.LatestCreated,
		CheckTime:      u.CheckTime,
		ResponseTimeMs: u.ResponseTimeMs,
		Error:          kit.FromPtr(u.LastError),
		BlockedReason:  kit.Ternary(u.HasUpdate, kit.FromPtr(u.BlockedReason), ""),
		AuthMethod:     kit.FromPtr(u.AuthMethod),
		AuthUsername:   kit.FromPtr(u.AuthUsername),
		AuthRegistry:   kit.FromPtr(u.AuthRegistry),
		UsedCredential: u.UsedCredential,
	}
}
