<script lang="ts" module>
	import type {
		FileTreeNode,
		GitBranchInfo,
		GitOpsSync,
		GitOpsSyncBody,
		GitRepository,
		Project
	} from '@getarcaneapp/types';
	import { z } from 'zod/v4';

	import { m } from '#lib/paraglide/messages.js';
	import type { FormInput } from '#lib/types/ui/form.js';
	import type { SearchPaginationSortRequest } from '#lib/types/ui/pagination.js';
	import type { ResolvedSettings } from '#lib/types/ui/settings.js';
	import { createForm, preventDefault } from '#lib/utils/settings.svelte.js';

	export type LockedLimits = Record<'files' | 'total' | 'binary', FormInput<number> | undefined>;

	export function gitOpsSyncFormSchema(syncMode: () => NonNullable<GitOpsSync['mode']>) {
		const limit = z.int(m.non_negative_integer()).nonnegative(m.non_negative_integer());
		const positiveInteger = z.int(m.positive_integer()).positive(m.positive_integer());
		return z
			.object({
				name: z.string().trim(),
				projectId: z.string(),
				repositoryId: z.string().min(1, m.common_required()),
				branch: z.string().trim().min(1, m.common_required()),
				composePath: z.string().trim(),
				composeOverridePath: z.string().trim(),
				envContent: z.string(),
				backupDirectory: z.string().trim(),
				commitMessage: z.string().trim(),
				backupPaths: z.array(z.string()),
				discoverPath: z.string().trim(),
				discoverInclude: z.string(),
				discoverExclude: z.string(),
				discoverPrune: z.boolean(),
				includeEnvFile: z.boolean(),
				backupOnSave: z.boolean(),
				syncDirectory: z.boolean(),
				pullImageAfterSync: z.boolean(),
				redeployPolicy: z.enum(['running', 'always', 'never']),
				maxSyncFiles: limit,
				maxSyncTotalSizeMb: limit,
				maxSyncBinarySizeMb: limit,
				autoSync: z.boolean(),
				syncInterval: positiveInteger,
				preDeployScriptPath: z.string().trim(),
				preDeployRunnerImage: z.string().trim(),
				preDeployTimeoutSec: positiveInteger,
				preDeployNetworkMode: z.string().trim(),
				preDeployEnv: z.string(),
				preDeployExtraMounts: z.string().trim()
			})
			.check((ctx) => {
				const value = ctx.value;
				const currentMode = syncMode();
				if (currentMode === 'backup' || currentMode === 'bidirectional') {
					if (currentMode === 'backup' && !value.projectId) {
						ctx.issues.push({ code: 'custom', message: m.project_required(), path: ['projectId'], input: value });
					}
					if (currentMode === 'bidirectional' && !value.projectId && !value.name) {
						ctx.issues.push({ code: 'custom', message: m.common_name_required(), path: ['name'], input: value });
					}
					if (!value.backupDirectory) {
						ctx.issues.push({
							code: 'custom',
							message: m.destination_folder_required(),
							path: ['backupDirectory'],
							input: value
						});
					}
					if (value.commitMessage.length > 200) {
						ctx.issues.push({
							code: 'custom',
							message: m.common_max_length({ field: m.commit_message(), maxLength: 200 }),
							path: ['commitMessage'],
							input: value
						});
					}
					return;
				}

				if (!value.name) {
					ctx.issues.push({ code: 'custom', message: m.common_name_required(), path: ['name'], input: value });
				}
				if (currentMode === 'deploy' && !value.composePath) {
					ctx.issues.push({ code: 'custom', message: m.common_required(), path: ['composePath'], input: value });
				}
			});
	}

	export type GitOpsSyncFormSchema = ReturnType<typeof gitOpsSyncFormSchema>;
	export type GitOpsSyncFormState = ReturnType<typeof createForm<GitOpsSyncFormSchema>>;
	export type GitOpsSyncTargetType = 'project' | 'swarm_stack';
	export type GitOpsSyncBrowseTarget = 'compose' | 'override' | 'preDeployScript';
</script>

<script lang="ts">
	import { Button } from '@getarcaneapp/ui/button';
	import { Spinner } from '@getarcaneapp/ui/spinner';
	import { createQuery } from '@tanstack/svelte-query';
	import { RadioGroup as RadioGroupPrimitive } from 'bits-ui';
	import { untrack } from 'svelte';
	import { SvelteMap, SvelteSet } from 'svelte/reactivity';

	import FileBrowserDialog from '#lib/components/dialogs/file-browser-dialog.svelte';
	import EnvironmentDestinationSelect from '#lib/components/form/environment-destination-select.svelte';
	import { useWorkspaceFolders } from '#lib/hooks/use-workspace-folders.svelte.js';
	import { FolderOpenIcon } from '#lib/icons/index.js';
	import { gitRepositoryBranchesQuery, gitRepositoryListQuery } from '#lib/query/git-repositories.js';
	import { gitOpsSyncListForEnvironmentQuery } from '#lib/query/gitops.js';
	import { projectWorkspaceFolderQuery } from '#lib/query/projects.js';
	import { projectListForEnvironmentQuery } from '#lib/query/projects.js';
	import { environmentStore } from '#lib/stores/environment.store.svelte.js';
	import { hasPermission } from '#lib/utils/auth.js';
	import { changedFields } from '#lib/utils/payload.js';
	import type { WorkspaceDisplayEntry } from '#lib/utils/workspace-files.js';

	import GitOpsSyncBackupFields from './gitops-sync-backup-fields.svelte';
	import GitOpsSyncFormFields from './gitops-sync-form-fields.svelte';
	import GitOpsSyncSourceFields from './gitops-sync-source-fields.svelte';

	type GitOpsSyncFormProps = {
		open: boolean;
		syncToEdit: GitOpsSync | null;
		environmentId: string;
		mode: NonNullable<GitOpsSync['mode']>;
		targetType?: string;
		projectId?: string;
		settings: ResolvedSettings;
		onSubmit: (detail: { sync: GitOpsSyncBody; isEditMode: boolean }) => void;
	};

	let {
		open,
		syncToEdit,
		environmentId = $bindable(),
		mode = $bindable(),
		targetType,
		projectId,
		settings: agentSettings,
		onSubmit
	}: GitOpsSyncFormProps = $props();

	const isEditMode = $derived(!!syncToEdit);
	let showFileBrowser = $state(false);
	let fileBrowserTarget = $state<GitOpsSyncBrowseTarget>('compose');
	const fileBrowserDescription = $derived.by(() => {
		switch (fileBrowserTarget) {
			case 'preDeployScript':
				return m.git_sync_browse_files_description_script();
			case 'override':
				return m.select_compose_override_file();
			default:
				return m.git_sync_browse_files_description();
		}
	});

	const canManageLifecycle = $derived(hasPermission('gitops:lifecycle', environmentId));
	const modeAllowed = $derived<Record<NonNullable<GitOpsSync['mode']>, boolean>>({
		deploy: true,
		discover: true,
		backup: hasPermission('gitops:backup', environmentId),
		bidirectional: hasPermission('gitops:bidirectional', environmentId)
	});
	const hookConfigured = $derived(!!syncToEdit?.preDeployScriptPath?.trim());

	const composeFileFilter = (file: FileTreeNode) =>
		file.type === 'file' && (file.name.endsWith('.yml') || file.name.endsWith('.yaml'));

	function normalizeTargetType(value?: string | null): GitOpsSyncTargetType {
		return value === 'swarm_stack' ? 'swarm_stack' : 'project';
	}

	function composePathFor(type: GitOpsSyncTargetType): string {
		return type === 'swarm_stack' ? 'compose.yml' : 'docker-compose.yml';
	}

	let selectedTargetType = $state<GitOpsSyncTargetType>(
		untrack(() => normalizeTargetType(syncToEdit?.targetType ?? targetType))
	);

	const envFileName = '.env';
	const bytesPerMegabyte = 1024 * 1024;

	function bytesToMegabytes(value: number | undefined, fallback: number): number {
		if (value === undefined) return fallback;
		return Math.round(value / bytesPerMegabyte);
	}

	function megabytesToBytes(value: number): number {
		return value * bytesPerMegabyte;
	}

	const settings = $derived(agentSettings.values);
	const lifecycleEnabled = $derived(settings.lifecycleEnabled ?? false);

	function formValues(): z.infer<GitOpsSyncFormSchema> {
		let maxSyncFiles = settings.gitSyncMaxFiles ?? 0;
		let maxSyncTotalSizeMb = settings.gitSyncMaxTotalSizeMb ?? 0;
		let maxSyncBinarySizeMb = settings.gitSyncMaxBinarySizeMb ?? 0;
		let preDeployRunnerImage = settings.lifecycleDefaultRunnerImage?.trim() || 'alpine:latest';
		if (syncToEdit) {
			maxSyncFiles = syncToEdit.maxSyncFiles ?? 0;
			maxSyncTotalSizeMb = bytesToMegabytes(syncToEdit.maxSyncTotalSize, 0);
			maxSyncBinarySizeMb = bytesToMegabytes(syncToEdit.maxSyncBinarySize, 0);
			preDeployRunnerImage = syncToEdit.preDeployRunnerImage ?? '';
		}
		let initialRedeployPolicy: 'running' | 'always' | 'never' = 'running';
		if (syncToEdit?.redeployPolicy) {
			initialRedeployPolicy = syncToEdit.redeployPolicy;
		} else if (syncToEdit?.redeployAfterSync) {
			initialRedeployPolicy = 'always';
		}
		return {
			name: syncToEdit?.name ?? '',
			projectId: syncToEdit?.projectId ?? projectId ?? '',
			repositoryId: syncToEdit?.repositoryId ?? '',
			branch: syncToEdit?.branch ?? 'main',
			composePath: syncToEdit?.composePath ?? composePathFor(selectedTargetType),
			composeOverridePath: syncToEdit?.composeOverridePath ?? '',
			envContent: syncToEdit?.envContent ?? '',
			backupDirectory: syncToEdit?.backupDirectory ?? '',
			commitMessage: syncToEdit?.commitMessage ?? '',
			backupPaths: syncToEdit?.backupPaths ?? [],
			discoverPath: syncToEdit?.discoverPath ?? '',
			discoverInclude: (syncToEdit?.discoverInclude ?? []).join('\n'),
			discoverExclude: (syncToEdit?.discoverExclude ?? []).join('\n'),
			discoverPrune: syncToEdit?.discoverPrune ?? false,
			includeEnvFile: syncToEdit?.backupPaths?.includes(envFileName) ?? false,
			backupOnSave: syncToEdit?.backupOnSave ?? true,
			syncDirectory: syncToEdit?.syncDirectory ?? false,
			pullImageAfterSync: syncToEdit?.pullImageAfterSync ?? false,
			redeployPolicy: initialRedeployPolicy,
			maxSyncFiles,
			maxSyncTotalSizeMb,
			maxSyncBinarySizeMb,
			autoSync: syncToEdit?.autoSync ?? true,
			syncInterval: syncToEdit?.syncInterval ?? 5,
			preDeployScriptPath: syncToEdit?.preDeployScriptPath ?? '',
			preDeployRunnerImage,
			preDeployTimeoutSec: syncToEdit?.preDeployTimeoutSec ?? 60,
			preDeployNetworkMode: syncToEdit?.preDeployNetworkMode ?? 'none',
			preDeployEnv: syncToEdit?.preDeployEnv ?? '',
			preDeployExtraMounts: syncToEdit?.preDeployExtraMounts ?? ''
		};
	}

	function agentLimit(key: 'gitSyncMaxFiles' | 'gitSyncMaxTotalSizeMb' | 'gitSyncMaxBinarySizeMb') {
		const meta = agentSettings.meta[key];
		if (!meta || meta.source === 'default') return undefined;
		return { value: settings[key] ?? 0, error: null };
	}

	const lockedLimits = $derived({
		files: agentLimit('gitSyncMaxFiles'),
		total: agentLimit('gitSyncMaxTotalSizeMb'),
		binary: mode === 'bidirectional' ? undefined : agentLimit('gitSyncMaxBinarySizeMb')
	});
	const form = createForm(
		gitOpsSyncFormSchema(() => mode),
		untrack(formValues)
	);
	const inputs = form.inputs;

	const repositoriesQuery = createQuery(() => ({
		...gitRepositoryListQuery({ pagination: { page: 1, limit: 100 } }),
		enabled: open
	}));
	const repositories = $derived<GitRepository[]>(repositoriesQuery.data?.data ?? []);
	const loadingRepositories = $derived(repositoriesQuery.isPending || repositoriesQuery.isFetching);

	const selectedRepository = $derived.by(() => {
		let repository = repositories.find((item) => item.id === inputs.repositoryId.value);
		if (!repository && !isEditMode && repositories.length === 1) repository = repositories[0];
		if (!repository) return undefined;
		return { value: repository.id, label: repository.name };
	});

	const branchesQuery = createQuery(() => {
		const repositoryId = selectedRepository?.value || '';
		return {
			...gitRepositoryBranchesQuery(repositoryId),
			enabled: open && !!repositoryId
		};
	});
	const branches = $derived<GitBranchInfo[]>(branchesQuery.data?.branches ?? []);
	const loadingBranches = $derived(
		!!selectedRepository?.value && (branchesQuery.isPending || branchesQuery.isFetching)
	);

	function normalizeLifecycleNetworkMode(value: string | undefined | null): string {
		return value?.trim() || 'none';
	}

	function existingLifecycleSnapshot(sync: GitOpsSync | null) {
		return {
			scriptPath: sync?.preDeployScriptPath?.trim() ?? '',
			runnerImage: sync?.preDeployRunnerImage?.trim() ?? '',
			timeoutSec: sync?.preDeployTimeoutSec ?? 60,
			networkMode: normalizeLifecycleNetworkMode(sync?.preDeployNetworkMode),
			env: sync?.preDeployEnv?.trim() ?? '',
			extraMounts: sync?.preDeployExtraMounts?.trim() ?? ''
		};
	}

	const showsLifecycleFields = $derived(
		mode !== 'backup' && lifecycleEnabled && canManageLifecycle && selectedTargetType === 'project'
	);

	function shouldSubmitLifecycleFields(data: z.infer<GitOpsSyncFormSchema>): boolean {
		if (!showsLifecycleFields) return false;

		const scriptPath = data.preDeployScriptPath;
		if (!isEditMode) {
			return scriptPath !== '';
		}

		const existing = existingLifecycleSnapshot(syncToEdit);
		if (scriptPath === '' && existing.scriptPath === '') {
			return false;
		}

		return (
			scriptPath !== existing.scriptPath ||
			data.preDeployRunnerImage !== existing.runnerImage ||
			data.preDeployTimeoutSec !== existing.timeoutSec ||
			normalizeLifecycleNetworkMode(data.preDeployNetworkMode) !== existing.networkMode ||
			data.preDeployEnv.trim() !== existing.env ||
			data.preDeployExtraMounts !== existing.extraMounts
		);
	}

	const selectedBranch = $derived.by(() => {
		const value = inputs.branch.value;
		if (isEditMode || branches.length === 0 || branches.some((branch) => branch.name === value)) return value;
		const fallback = branches.find((branch) => branch.isDefault) ?? (branches.length === 1 ? branches[0] : undefined);
		return fallback?.name ?? value;
	});

	const isBackupMode = $derived(mode === 'backup');
	const isBidirectionalMode = $derived(mode === 'bidirectional');
	const isDiscoverMode = $derived(mode === 'discover');
	const pushesToGit = $derived(mode === 'backup' || mode === 'bidirectional');

	const allDirectionOptions = [
		{ value: 'deploy', label: m.pull(), description: m.deploy_from_git_description() },
		{ value: 'discover', label: m.git_sync_discover(), description: m.git_sync_discover_description() },
		{ value: 'backup', label: m.push(), description: m.back_up_to_git_description() },
		{ value: 'bidirectional', label: m.pull_and_push(), description: m.pull_and_push_description() }
	] satisfies { value: NonNullable<GitOpsSync['mode']>; label: string; description: string }[];
	const directionOptions = $derived(allDirectionOptions.filter((option) => isEditMode || modeAllowed[option.value]));
	const selectedDirection = $derived(allDirectionOptions.find((option) => option.value === mode));

	const projectListOptions: SearchPaginationSortRequest = {
		pagination: { page: 1, limit: 200 },
		sort: { column: 'name', direction: 'asc' }
	};

	const projectsQuery = createQuery(() => ({
		...projectListForEnvironmentQuery(environmentId, projectListOptions),
		enabled: open
	}));

	const pushSyncListOptions: SearchPaginationSortRequest = {
		pagination: { page: 1, limit: -1 },
		filters: { mode: 'backup,bidirectional' }
	};

	const pushSyncsQuery = createQuery(() => ({
		...gitOpsSyncListForEnvironmentQuery(environmentId, pushSyncListOptions),
		enabled: open && pushesToGit && !isEditMode
	}));
	const pushedProjectIds = $derived(
		new Set((pushSyncsQuery.data?.data ?? []).map((sync) => sync.projectId).filter((id): id is string => !!id))
	);

	const projects = $derived<Project[]>(projectsQuery.data?.data ?? []);
	const projectOptions = $derived(projects.map((project) => ({ value: project.id, label: project.name })));
	const backupProjectOptions = $derived.by(() => {
		if (isEditMode) return projectOptions;
		return projects
			.filter((project) => !pushedProjectIds.has(project.id) && !(isBidirectionalMode && project.gitOpsManagedBy))
			.map((project) => ({ value: project.id, label: project.name }));
	});
	const selectedProjectId = $derived.by(() => {
		const value = inputs.projectId.value;
		if (!pushesToGit || isEditMode || backupProjectOptions.some((option) => option.value === value)) return value;
		if (value) return '';
		return backupProjectOptions.length === 1 && !isBidirectionalMode ? (backupProjectOptions[0]?.value ?? '') : '';
	});
	const selectedProject = $derived(projects.find((project) => project.id === selectedProjectId));
	const suggestedBackupDirectory = $derived.by(() => {
		if (!selectedProject) return inputs.composePath.value.split('/').slice(0, -1).join('/');
		// Display names can hold slashes, backslashes, colons or dots that the backend rejects in a repository path.
		const environmentFolder = environmentStore.available
			.find((env) => env.id === environmentId)
			?.name.trim()
			.replace(/[^\p{L}\p{N}_-]+/gu, '-');
		return [environmentFolder, selectedProject.name].filter(Boolean).join('/');
	});
	const effectiveBackupDirectory = $derived(inputs.backupDirectory.value.trim() || suggestedBackupDirectory);
	const hookBrowseRoot = $derived.by(() => {
		if (isBidirectionalMode) return effectiveBackupDirectory;
		if (isDiscoverMode) return inputs.discoverPath.value.trim();
		const composePath = inputs.composePath.value;
		return composePath.includes('/') ? composePath.slice(0, composePath.lastIndexOf('/')) : '';
	});

	const workspaceFolders = useWorkspaceFolders({
		folderQuery: (path) => projectWorkspaceFolderQuery(environmentId, selectedProjectId, path),
		enabled: () => open && pushesToGit && !!selectedProjectId
	});
	const loadingWorkspace = $derived(
		!!selectedProjectId && (!!workspaceFolders.root?.isPending || !!workspaceFolders.root?.isFetching)
	);

	function isEnvFile(name: string): boolean {
		const lowered = name.toLowerCase();
		return lowered === envFileName || lowered.startsWith('.env.') || lowered.endsWith('.env');
	}

	function isEnvPath(path: string): boolean {
		return isEnvFile(path.split('/').pop() ?? '');
	}

	const initialBackupPaths = $derived.by<ReadonlySet<string>>(() => {
		const stored = syncToEdit?.projectId === selectedProjectId ? (syncToEdit?.backupPaths ?? []) : [];
		return new Set(stored.filter((path) => path !== envFileName));
	});
	const selectionOverrides = new SvelteMap<string, SvelteSet<string>>();
	const selectedPaths = $derived<ReadonlySet<string>>(selectionOverrides.get(selectedProjectId) ?? initialBackupPaths);

	function editableSelection(): SvelteSet<string> {
		const existing = selectionOverrides.get(selectedProjectId);
		if (existing) return existing;
		const created = new SvelteSet(initialBackupPaths);
		selectionOverrides.set(selectedProjectId, created);
		return created;
	}

	function ancestorSelected(path: string): boolean {
		const segments = path.split('/');
		for (let index = 1; index < segments.length; index++) {
			if (selectedPaths.has(segments.slice(0, index).join('/'))) return true;
		}
		return false;
	}

	function isNodeChecked(node: WorkspaceDisplayEntry): boolean {
		if (selectedPaths.has(node.relativePath)) return true;
		if (!node.isDirectory && isEnvFile(node.name)) return false;
		return ancestorSelected(node.relativePath);
	}

	function isNodeLocked(node: WorkspaceDisplayEntry): boolean {
		if (!node.isDirectory && isEnvFile(node.name)) return false;
		return ancestorSelected(node.relativePath);
	}

	function toggleNode(node: WorkspaceDisplayEntry, checked: boolean) {
		if (isNodeLocked(node)) return;
		const selection = editableSelection();
		if (!checked) {
			selection.delete(node.relativePath);
			return;
		}
		selection.add(node.relativePath);
		if (!node.isDirectory) return;
		for (const path of selection) {
			if (path !== node.relativePath && path.startsWith(`${node.relativePath}/`) && !isEnvPath(path)) {
				selection.delete(path);
			}
		}
	}

	const backupPaths = $derived.by(() => {
		if (isBidirectionalMode) {
			return [...selectedPaths]
				.filter((path) => !isEnvPath(path) || initialBackupPaths.has(path))
				.sort((a, b) => a.localeCompare(b));
		}
		return [...selectedPaths, ...(inputs.includeEnvFile.value ? [envFileName] : [])].sort((a, b) => a.localeCompare(b));
	});
	const hasSelectedEnvFile = $derived(!isBidirectionalMode && [...selectedPaths].some((path) => isEnvPath(path)));
	const workspaceFiles = $derived.by(() => {
		if (!isBidirectionalMode) return workspaceFolders.files;
		return workspaceFolders.files.filter(
			(entry) => entry.isDirectory || !isEnvFile(entry.name) || initialBackupPaths.has(entry.relativePath)
		);
	});
	const backupNamePlaceholder = $derived.by(() => {
		if (isBidirectionalMode && !selectedProject) return m.common_name_placeholder();
		if (isBidirectionalMode) return m.project_git_sync_name({ name: selectedProject?.name ?? '' });
		return m.project_backup_name({ name: selectedProject?.name ?? '' });
	});
	const backupSummaryDestination = $derived(
		`${selectedRepository?.label ?? ''} · ${selectedBranch} / ${effectiveBackupDirectory}`
	);
	const showBackupSummary = $derived(!!selectedProject && !!selectedRepository && backupPaths.length > 0);

	function handleTargetTypeChange(value: GitOpsSyncTargetType) {
		const previousDefault = composePathFor(selectedTargetType);
		selectedTargetType = value;
		if (value === 'swarm_stack') {
			inputs.projectId.value = '';
			if (inputs.redeployPolicy.value === 'never') {
				inputs.redeployPolicy.value = 'running';
			}
		}
		if (inputs.composePath.value === previousDefault) {
			inputs.composePath.value = composePathFor(value);
		}
	}

	function handleModeChange(value: NonNullable<GitOpsSync['mode']>) {
		mode = value;
		if (value !== 'bidirectional') return;
		if (selectedTargetType !== 'project') handleTargetTypeChange('project');
	}

	function buildBackupPayload(data: z.infer<GitOpsSyncFormSchema>): GitOpsSyncBody {
		const name = data.name || backupNamePlaceholder;
		const repositoryId = selectedRepository?.value || data.repositoryId;

		if (!isEditMode || !syncToEdit) {
			return {
				name,
				mode: 'backup',
				projectId: data.projectId,
				repositoryId,
				branch: data.branch,
				backupDirectory: data.backupDirectory,
				commitMessage: data.commitMessage,
				backupPaths,
				backupOnSave: data.backupOnSave,
				autoSync: data.autoSync,
				syncInterval: data.syncInterval
			};
		}

		return changedFields(
			{
				...syncToEdit,
				commitMessage: syncToEdit.commitMessage ?? '',
				backupPaths: [...(syncToEdit.backupPaths ?? [])].sort((a, b) => a.localeCompare(b))
			},
			{
				name,
				commitMessage: data.commitMessage,
				repositoryId,
				branch: data.branch,
				autoSync: data.autoSync,
				syncInterval: data.syncInterval,
				backupOnSave: data.backupOnSave,
				backupPaths
			}
		);
	}

	function syncLimitFields(data: z.infer<GitOpsSyncFormSchema>) {
		return {
			...(!lockedLimits.files && { maxSyncFiles: data.maxSyncFiles }),
			...(!lockedLimits.total && { maxSyncTotalSize: megabytesToBytes(data.maxSyncTotalSizeMb) }),
			...(!isBidirectionalMode &&
				!lockedLimits.binary && { maxSyncBinarySize: megabytesToBytes(data.maxSyncBinarySizeMb) })
		};
	}

	function buildBidirectionalPayload(data: z.infer<GitOpsSyncFormSchema>): GitOpsSyncBody {
		const fields = {
			name: data.name || backupNamePlaceholder,
			repositoryId: selectedRepository?.value || data.repositoryId,
			branch: data.branch,
			envContent: data.envContent,
			syncDirectory: data.syncDirectory,
			pullImageAfterSync: data.pullImageAfterSync,
			redeployPolicy: data.redeployPolicy,
			...syncLimitFields(data),
			autoSync: data.autoSync,
			syncInterval: data.syncInterval,
			commitMessage: data.commitMessage,
			backupOnSave: data.backupOnSave,
			backupPaths
		};

		if (!isEditMode || !syncToEdit) {
			return {
				...fields,
				mode: 'bidirectional',
				targetType: 'project',
				projectId: data.projectId,
				composePath: data.composePath,
				backupDirectory: data.backupDirectory
			};
		}

		return changedFields<GitOpsSyncBody, keyof GitOpsSyncBody>(
			{
				...syncToEdit,
				envContent: syncToEdit.envContent ?? '',
				commitMessage: syncToEdit.commitMessage ?? '',
				backupPaths: [...(syncToEdit.backupPaths ?? [])].sort((a, b) => a.localeCompare(b))
			},
			fields
		);
	}

	function parsePatternLines(raw: string): string[] {
		return raw
			.split(/\r?\n/)
			.map((line) => line.trim())
			.filter(Boolean);
	}

	function buildDiscoverPayload(data: z.infer<GitOpsSyncFormSchema>): GitOpsSyncBody {
		const discoverInclude = parsePatternLines(data.discoverInclude);
		const discoverExclude = parsePatternLines(data.discoverExclude);
		const fields: GitOpsSyncBody = {
			name: data.name,
			repositoryId: selectedRepository?.value || data.repositoryId,
			branch: data.branch,
			targetType: selectedTargetType,
			envContent: data.envContent,
			discoverPath: data.discoverPath,
			discoverInclude,
			discoverExclude,
			discoverPrune: data.discoverPrune,
			syncDirectory: data.syncDirectory,
			pullImageAfterSync: data.pullImageAfterSync,
			redeployPolicy: data.redeployPolicy,
			...syncLimitFields(data),
			autoSync: data.autoSync,
			syncInterval: data.syncInterval
		};

		if (!isEditMode || !syncToEdit) {
			return {
				...fields,
				mode: 'discover'
			};
		}

		return changedFields<GitOpsSyncBody, keyof GitOpsSyncBody>(
			{
				...syncToEdit,
				envContent: syncToEdit.envContent ?? '',
				discoverPath: syncToEdit.discoverPath ?? '',
				discoverInclude: syncToEdit.discoverInclude ?? [],
				discoverExclude: syncToEdit.discoverExclude ?? [],
				discoverPrune: syncToEdit.discoverPrune ?? false
			},
			fields
		);
	}

	function applyLifecycleFields(data: z.infer<GitOpsSyncFormSchema>, payload: GitOpsSyncBody) {
		if (!shouldSubmitLifecycleFields(data)) return payload;
		return {
			...payload,
			preDeployScriptPath: data.preDeployScriptPath,
			preDeployRunnerImage: data.preDeployRunnerImage,
			preDeployTimeoutSec: data.preDeployTimeoutSec,
			preDeployNetworkMode: normalizeLifecycleNetworkMode(data.preDeployNetworkMode),
			preDeployEnv: data.preDeployEnv,
			preDeployExtraMounts: data.preDeployExtraMounts
		};
	}

	// Numbers the user can no longer see or edit must not block the form.
	function restoreHiddenNumbers() {
		const initial = formValues();
		const hidden = {
			maxSyncFiles: isBackupMode || !!lockedLimits.files,
			maxSyncTotalSizeMb: isBackupMode || !!lockedLimits.total,
			maxSyncBinarySizeMb: pushesToGit || !!lockedLimits.binary,
			syncInterval: !inputs.autoSync.value,
			preDeployTimeoutSec: !showsLifecycleFields
		};
		for (const key of [
			'maxSyncFiles',
			'maxSyncTotalSizeMb',
			'maxSyncBinarySizeMb',
			'syncInterval',
			'preDeployTimeoutSec'
		] as const) {
			if (hidden[key] && !form.schema.shape[key].safeParse(inputs[key].value).success) inputs[key].value = initial[key];
		}
	}

	function handleSubmit() {
		restoreHiddenNumbers();
		if (selectedRepository) inputs.repositoryId.value = selectedRepository.value;
		inputs.branch.value = selectedBranch;
		if (pushesToGit) inputs.projectId.value = selectedProjectId;
		inputs.backupPaths.value = backupPaths;
		if (!isEditMode && pushesToGit && !inputs.backupDirectory.value.trim()) {
			inputs.backupDirectory.value = suggestedBackupDirectory;
		}
		const data = form.validate();
		if (!data) return;

		if (isBackupMode) {
			onSubmit({ sync: buildBackupPayload(data), isEditMode });
			return;
		}

		if (isBidirectionalMode) {
			onSubmit({ sync: applyLifecycleFields(data, buildBidirectionalPayload(data)), isEditMode });
			return;
		}

		if (isDiscoverMode) {
			onSubmit({ sync: applyLifecycleFields(data, buildDiscoverPayload(data)), isEditMode });
			return;
		}

		const fields: GitOpsSyncBody = {
			name: data.name,
			repositoryId: selectedRepository?.value || data.repositoryId,
			branch: data.branch,
			composePath: data.composePath,
			composeOverridePath: data.composeOverridePath,
			envContent: data.envContent,
			targetType: selectedTargetType,
			projectName: selectedProject?.name ?? data.name,
			syncDirectory: data.syncDirectory,
			pullImageAfterSync: data.pullImageAfterSync,
			redeployPolicy: data.redeployPolicy,
			...syncLimitFields(data),
			autoSync: data.autoSync,
			syncInterval: data.syncInterval
		};

		let payload: GitOpsSyncBody = {
			...fields,
			...(data.projectId ? { projectId: data.projectId } : {})
		};
		if (isEditMode && syncToEdit) {
			payload = changedFields<GitOpsSyncBody, keyof GitOpsSyncBody>(
				{
					...syncToEdit,
					composeOverridePath: syncToEdit.composeOverridePath ?? '',
					envContent: syncToEdit.envContent ?? ''
				},
				fields
			);
		}

		onSubmit({ sync: applyLifecycleFields(data, payload), isEditMode });
	}
</script>

{#snippet browseButton(target: GitOpsSyncBrowseTarget)}
	<Button
		type="button"
		variant="outline"
		size="icon"
		onclick={() => {
			fileBrowserTarget = target;
			showFileBrowser = true;
		}}
		disabled={!selectedRepository?.value || !selectedBranch}
		title={m.git_sync_browse_files_title()}
	>
		<FolderOpenIcon class="size-4" />
	</Button>
{/snippet}

{#snippet sourceFields(showComposePath: boolean)}
	<GitOpsSyncSourceFields
		{form}
		{repositories}
		{branches}
		{loadingBranches}
		{selectedRepository}
		{selectedBranch}
		{showComposePath}
		composePlaceholder={composePathFor(selectedTargetType)}
		{browseButton}
	/>
{/snippet}

{#snippet composeBadge(file: FileTreeNode)}
	{#if composeFileFilter(file)}
		<span class="ml-auto rounded-xl bg-primary/10 px-2 py-0.5 text-xs text-primary">
			{m.compose()}
		</span>
	{/if}
{/snippet}

{#snippet composeFooterHint()}
	<p class="text-xs text-muted-foreground">{m.git_sync_browse_hint()}</p>
{/snippet}

{#if loadingRepositories}
	<div class="flex items-center justify-center py-8">
		<Spinner class="size-6" />
	</div>
{:else}
	<form id="sync-form" onsubmit={preventDefault(handleSubmit)} class="grid gap-5 py-2">
		{#if !isEditMode}
			<EnvironmentDestinationSelect bind:value={environmentId} permission="gitops:create" variant="field" />
		{/if}
		{#if isEditMode}
			<p class="text-xs text-muted-foreground">
				<span class="font-medium text-foreground">{selectedDirection?.label}</span>
				· {selectedDirection?.description}
			</p>
		{:else}
			<div class="space-y-2">
				<RadioGroupPrimitive.Root
					class="inline-flex max-w-full flex-wrap items-center justify-start gap-1 rounded-lg border border-border/60 bg-muted/40 p-1 text-muted-foreground"
					value={mode}
					onValueChange={(value) => handleModeChange(value as NonNullable<GitOpsSync['mode']>)}
					aria-label={m.direction()}
				>
					{#each directionOptions as option (option.value)}
						<RadioGroupPrimitive.Item
							id={`sync-mode-${option.value}`}
							value={option.value}
							class="inline-flex items-center justify-center gap-1.5 rounded-md px-3 py-1.5 text-sm font-medium whitespace-nowrap text-muted-foreground ring-offset-background transition-colors hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none data-[state=checked]:bg-primary/15 data-[state=checked]:text-primary-text data-[state=checked]:ring-1 data-[state=checked]:ring-primary/30"
						>
							{option.label}
						</RadioGroupPrimitive.Item>
					{/each}
				</RadioGroupPrimitive.Root>
				<p class="text-xs text-muted-foreground">{selectedDirection?.description}</p>
			</div>
		{/if}

		{#if pushesToGit}
			<GitOpsSyncBackupFields
				{form}
				bidirectional={isBidirectionalMode}
				{isEditMode}
				{selectedProjectId}
				{backupProjectOptions}
				{backupNamePlaceholder}
				{suggestedBackupDirectory}
				{workspaceFiles}
				loadedFolders={workspaceFolders.loaded}
				onOpenFolder={workspaceFolders.load}
				{loadingWorkspace}
				{isNodeChecked}
				{isNodeLocked}
				onToggleNode={toggleNode}
				{isEnvFile}
				{hasSelectedEnvFile}
				{backupPaths}
				{showBackupSummary}
				{backupSummaryDestination}
				source={sourceFields}
			/>
		{/if}
		{#if !isBackupMode}
			<GitOpsSyncFormFields
				{form}
				bidirectional={isBidirectionalMode}
				discover={isDiscoverMode}
				{isEditMode}
				{selectedTargetType}
				onTargetTypeChange={handleTargetTypeChange}
				{projectOptions}
				lockSyncDirectory={!canManageLifecycle && hookConfigured}
				{lockedLimits}
				{lifecycleEnabled}
				{canManageLifecycle}
				{hookConfigured}
				source={sourceFields}
				{browseButton}
			/>
		{/if}
	</form>
{/if}

<FileBrowserDialog
	bind:open={showFileBrowser}
	repositoryId={selectedRepository?.value || ''}
	branch={selectedBranch}
	description={fileBrowserDescription}
	rootPath={fileBrowserTarget === 'preDeployScript' ? hookBrowseRoot : ''}
	fileFilter={fileBrowserTarget === 'preDeployScript' ? undefined : composeFileFilter}
	fileBadge={fileBrowserTarget === 'preDeployScript' ? undefined : composeBadge}
	footerHint={fileBrowserTarget === 'preDeployScript' ? undefined : composeFooterHint}
	onSelect={(path) => {
		switch (fileBrowserTarget) {
			case 'preDeployScript':
				inputs.preDeployScriptPath.value = path;
				break;
			case 'override':
				inputs.composeOverridePath.value = path;
				break;
			default:
				inputs.composePath.value = path;
		}
	}}
/>
