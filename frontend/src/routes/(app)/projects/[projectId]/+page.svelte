<script lang="ts">
	import { afterNavigate } from '$app/navigation';
	import { page } from '$app/state';
	import type {
		Project,
		ProjectEdit,
		ProjectIncludeFile,
		ProjectRevisionDetail,
		ProjectTag,
		UserPreferences,
		WorkspaceFileChange,
		WorkspaceFileContent
	} from '@getarcaneapp/types';
	import * as Alert from '@getarcaneapp/ui/alert';
	import { ArcaneButton } from '@getarcaneapp/ui/arcane-button';
	import * as ArcaneTooltip from '@getarcaneapp/ui/arcane-tooltip';
	import { Badge } from '@getarcaneapp/ui/badge';
	import { Switch } from '@getarcaneapp/ui/switch';
	import * as Tabs from '@getarcaneapp/ui/tabs';
	import { cn } from '@getarcaneapp/ui/utils';
	import { createMutation, createQuery, matchQuery, useQueryClient } from '@tanstack/svelte-query';
	import { mode } from 'mode-watcher';
	import { PersistedState } from 'runed';
	import { onMount, tick, untrack } from 'svelte';
	import { toast } from 'svelte-sonner';
	import { SvelteSet } from 'svelte/reactivity';
	import { z } from 'zod/v4';

	import type { ActionButton } from '#lib/components/action-button-group/types.js';
	import ActionButtons from '#lib/components/action-buttons.svelte';
	import CodePanel from '#lib/components/code-panel.svelte';
	import ComposeFileEditorPanel from '#lib/components/compose-file-editor-panel.svelte';
	import { openConfirmDialog } from '#lib/components/confirm-dialog/index.js';
	import ProjectExportDialog from '#lib/components/dialogs/project-export-dialog.svelte';
	import ProjectTransferDialog, {
		projectTransferTargets
	} from '#lib/components/dialogs/project-transfer-dialog.svelte';
	import EditorTabStrip from '#lib/components/editor-tab-strip.svelte';
	import EnvironmentDestinationSelect from '#lib/components/form/environment-destination-select.svelte';
	import ProjectDirectorySelect from '#lib/components/form/project-directory-select.svelte';
	import ProjectGitBackupSummary from '#lib/components/gitops/project-git-backup-summary.svelte';
	import IconImage from '#lib/components/icon-image.svelte';
	import MetricsHistoryPanel from '#lib/components/metrics/metrics-history-panel.svelte';
	import ProjectTagEditor from '#lib/components/project-tag-editor.svelte';
	import ProjectUpdateItem from '#lib/components/project-update-item.svelte';
	import ResizableSplit from '#lib/components/resizable-split.svelte';
	import { type TabItem } from '#lib/components/tab-bar/index.js';
	import WorkspaceFileTreePanel from '#lib/components/workspace-file-tree-panel.svelte';
	import { useBackupActivity } from '#lib/hooks/use-backup-activity.svelte.js';
	import { useEnvironmentSettings } from '#lib/hooks/use-environment-settings.svelte.js';
	import { useUnsavedChangesGuard } from '#lib/hooks/use-unsaved-changes-guard.svelte.js';
	import { useUrlTab } from '#lib/hooks/use-url-tab.svelte.js';
	import { useWorkspaceFolders } from '#lib/hooks/use-workspace-folders.svelte.js';
	import {
		ArrowDownIcon,
		ArrowRightIcon,
		CreateFileIcon,
		TrashIcon,
		ProjectsIcon,
		LayersIcon,
		SettingsIcon,
		FileTextIcon,
		AlertIcon,
		GlobeIcon,
		CodeIcon,
		ClockIcon,
		ArrowsUpDownIcon,
		ExternalLinkIcon,
		SearchIcon,
		ResetIcon,
		GitBranchIcon,
		BackupIcon,
		StatsIcon,
		FolderMoveIcon,
		DownloadIcon
	} from '#lib/icons/index.js';
	import { RefreshIcon } from '#lib/icons/index.js';
	import TabbedPageLayout from '#lib/layouts/tabbed-page-layout.svelte';
	import { m } from '#lib/paraglide/messages.js';
	import { gitOpsSyncDetailQuery } from '#lib/query/gitops.js';
	import {
		projectDetailQuery,
		projectTagsQuery,
		projectWorkspaceFolderQuery,
		type ProjectTagOptions
	} from '#lib/query/projects.js';
	import { queryKeys } from '#lib/query/query-keys.js';
	import { activityService } from '#lib/services/activity-service.js';
	import { gitOpsSyncService } from '#lib/services/gitops-sync-service.js';
	import { projectService } from '#lib/services/project-service.js';
	import { projectWorkspaceService } from '#lib/services/project-workspace-service.js';
	import { activityToastOptions, extractActivityId } from '#lib/utils/activity-toast.js';
	import { extractApiErrorMessage, handleApiResultWithCallbacks } from '#lib/utils/api.js';
	import { hasPermission } from '#lib/utils/auth.js';
	import {
		composeFilesSchema,
		composeMayRenameManagedVolumes,
		composeTreeSplitProps,
		createProjectNameSchema,
		extractComposeYamlName,
		projectEditorLayoutPreference,
		resolveProjectEditorLayout,
		type ProjectEditorLayoutMode
	} from '#lib/utils/compose-flow.js';
	import { createDashboardWidget, pinDashboardAction } from '#lib/utils/dashboard-layout.js';
	import { getStatusVariant, getThemedIconUrl } from '#lib/utils/docker.js';
	import { environmentName, listScopes } from '#lib/utils/environments.js';
	import { capitalizeFirstLetter, withOccurrenceKeys } from '#lib/utils/formatting.js';
	import { gitOpsComposeEditUrl, gitOpsFileEditUrl, gitOpsProjectUrl } from '#lib/utils/gitops.js';
	import { clickOnShortcut, toGitRouteUrl, toSafeHref } from '#lib/utils/navigation.js';
	import { changedFields } from '#lib/utils/payload.js';
	import { createForm } from '#lib/utils/settings.svelte.js';
	import { globalVariablesToMap } from '#lib/utils/template-load.js';
	import { tryCatch } from '#lib/utils/try-catch.js';
	import { summarizeUpdateCheckResult } from '#lib/utils/update-actions.js';
	import {
		buildWorkspaceMultipartUpdate,
		isWorkspaceEntryLocked,
		isWorkspaceFileSelectionUnder,
		planWorkspaceFileMove,
		workspaceFileBasename,
		workspaceFileLanguage,
		workspaceFilePathMatches,
		workspaceFileServerPath,
		remapWorkspaceFileRecord,
		remapSelectedWorkspaceFileKey,
		removeWorkspaceFileRecord,
		readWorkspaceUpload,
		workspaceReadOnlyMessage,
		type WorkspaceDisplayEntry
	} from '#lib/utils/workspace-files.js';

	import EditableName from '../components/editable-name.svelte';
	import ProjectBackupsPanel from '../components/project-backups-panel.svelte';
	import ProjectHistorySheet from '../components/project-history-sheet.svelte';
	import ProjectJobsPanel from '../components/project-jobs-panel.svelte';
	import ProjectsLogsPanel from '../components/project-logs-panel.svelte';
	import ProjectServicesPanel from '../components/project-services-panel.svelte';
	import {
		planProjectWorkspaceFileCreate,
		planProjectWorkspaceFileRename,
		validateProjectWorkspaceFileName
	} from '../components/project-workspace-utils';

	let { data } = $props();
	const { envId, projectId, project: initialProject } = untrack(() => data);
	const queryClient = useQueryClient();

	const isLoading = $state({
		deploying: false,
		stopping: false,
		restarting: false,
		removing: false,
		importing: false,
		redeploying: false,
		destroying: false,
		pulling: false,
		saving: false,
		syncing: false,
		archiving: false
	});

	const canUpdateProject = $derived(hasPermission('projects:update', envId));
	const canSyncFromGit = $derived(hasPermission('gitops:sync', envId));
	const canArchiveProject = $derived(hasPermission('projects:archive', envId));
	const canViewProjectLogs = $derived(hasPermission('projects:logs', envId));
	let transferOpen = $state(false);
	let exportOpen = $state(false);

	let includeFilesState = $state<Record<string, string>>({});
	let loadedIncludeFileContents = $state.raw<Record<string, string>>({});
	let loadedDirectoryFileContents = $state.raw<Record<string, string>>({});
	let projectWorkspaceChanges = $state.raw<WorkspaceFileChange[]>([]);
	let projectWorkspaceContents = $state<Record<string, string>>({});
	let loadedProjectWorkspaceContents = $state.raw<Record<string, string>>({});
	let projectWorkspaceLoadErrors = $state.raw<Record<string, string>>({});
	let projectWorkspaceLoading = $state.raw<Record<string, boolean>>({});
	let projectWorkspaceFileMetadata = $state.raw<Record<string, WorkspaceFileContent>>({});
	let projectWorkspaceStagedFiles: Record<string, File> = {};
	let projectWorkspaceStagedUploadedText: Record<string, string> = {};
	let projectWorkspaceFilePromises: Record<string, Promise<ProjectIncludeFile | WorkspaceFileContent> | undefined> = {};
	const globalVariableMap = $derived(globalVariablesToMap(data.globalVariables));
	const projectSettings = useEnvironmentSettings(() => envId);
	const projectWorkspaceMaxFileSizeMb = $derived(projectSettings.current?.values.projectWorkspaceMaxFileSizeMb ?? 10);

	const detailQuery = createQuery(() => ({
		...projectDetailQuery(envId, projectId),
		initialData: initialProject,
		refetchOnMount: (query) => query.state.isInvalidated
	}));
	const tagsQuery = createQuery(() => projectTagsQuery(envId, [{ id: envId, name: environmentName(envId) }]));
	const availableProjectTags = $derived(tagsQuery.data?.tags ?? []);

	async function handleProjectTagToggle(name: string, attached: boolean, color: ProjectTag['color']) {
		const response = await projectService.updateProjectTag(projectId, name, attached, color, envId);
		queryClient.setQueryData<Project>(queryKeys.projects.detail(envId, projectId), (current) =>
			current ? { ...current, tags: response.tags } : current
		);
		if (attached) {
			queryClient.setQueryData<ProjectTagOptions>(
				queryKeys.projects.tags(envId),
				(current = { tags: [], failedEnvironments: [] }) => {
					if (current.tags.some((tag) => tag.name === name)) {
						return current;
					}
					return {
						...current,
						tags: [...current.tags, { name, color }].sort((a, b) => a.name.localeCompare(b.name))
					};
				}
			);
		}
		return response.tags;
	}

	const isDiscovered = $derived(!!(detailQuery.data ?? initialProject)?.isDiscovered);
	const projectWorkspaceFolders = useWorkspaceFolders({
		folderQuery: (path) => projectWorkspaceFolderQuery(envId, projectId, path),
		enabled: () => !!projectId && !isDiscovered,
		changes: () => projectWorkspaceChanges
	});

	const lifecycleSyncQuery = createQuery(() => {
		const syncId = detailQuery.data.gitOpsManagedBy;
		return {
			...gitOpsSyncDetailQuery(envId, syncId),
			enabled: !!syncId,
			staleTime: 30_000
		};
	});

	const lifecycleSync = $derived(lifecycleSyncQuery.data);
	const hasLifecycleHook = $derived(
		!!(lifecycleSync?.preDeployScriptPath && lifecycleSync.preDeployScriptPath.trim().length > 0)
	);

	const formSchema = composeFilesSchema.extend({
		name: createProjectNameSchema(() => serverName),
		overrideContent: z.string()
	});

	const initialProjectDetail =
		queryClient.getQueryData<Project>(queryKeys.projects.detail(envId, projectId)) ?? initialProject;
	// A background refresh must not advance the hash of an unsaved draft.
	let expectedComposeHash = $state(initialProjectDetail.composeHash);
	let historyOpen = $state(false);
	let restoredRevision = $state.raw<Pick<ProjectRevisionDetail, 'id' | 'overrideFileName'>>();
	let removeOverride = $state(false);
	const initialFormData = {
		name: initialProjectDetail.name ?? '',
		composeContent: initialProjectDetail.composeContent ?? '',
		envContent: initialProjectDetail.envContent ?? '',
		overrideContent: initialProjectDetail.overrideContent ?? ''
	};

	const form = createForm(formSchema, initialFormData);
	let inputs = $derived(form.inputs);

	function withLoadedProjectIncludeContent(details: Project | null | undefined): Project | null {
		if (!details) return null;

		return {
			...details,
			includeFiles: (details.includeFiles ?? []).map((file) => ({
				...file,
				content: file.content ?? loadedIncludeFileContents[file.relativePath]
			}))
		};
	}

	const project = $derived.by(() => {
		const detail = detailQuery.data ?? initialProject;
		if (!detail) return null;
		return withLoadedProjectIncludeContent(detail);
	});

	function revealReferencedFolders() {
		if (isDiscovered) return;
		const scriptPath = lifecycleSync?.preDeployScriptPath;
		projectWorkspaceFolders.reveal([
			...(scriptPath ? [scriptPath] : []),
			...(project?.includeFiles ?? [])
				.map((file) => file.relativePath)
				.filter((relativePath) => !relativePath.startsWith('../'))
		]);
	}

	const serverName = $derived(project?.name ?? '');
	const serverComposeContent = $derived(project?.composeContent ?? '');
	const serverEnvContent = $derived(project?.envContent ?? '');

	const configurationError = $derived(project?.configurationError);
	const composeActionsBlocked = $derived(!!configurationError?.blocksOperations);
	const configurationErrorMessage = $derived.by(() => {
		if (!configurationError) return undefined;
		const params = {
			path: configurationError.path,
			uid: configurationError.uid,
			gid: configurationError.gid
		};
		return configurationError.blocksOperations
			? m.env_file_unreadable_blocked(params)
			: m.env_file_unreadable_ignored(params);
	});
	const serverOverrideContent = $derived(project?.overrideContent ?? '');
	const serverIncludeFiles = $derived.by(() =>
		Object.fromEntries(
			(project?.includeFiles ?? []).flatMap((file) =>
				file.content === undefined ? [] : [[file.relativePath, file.content] as const]
			)
		)
	);
	const projectWorkspaceEntries = $derived.by(() =>
		projectWorkspaceFolders.displayFiles.map((file) => {
			const metadata = projectWorkspaceFileMetadata[file.relativePath];
			const entry = {
				...file,
				editable: metadata?.editable ?? file.editable,
				readOnlyReason: metadata?.readOnlyReason ?? file.readOnlyReason
			};
			return { ...entry, locked: isWorkspaceEntryLocked(entry) };
		})
	);
	const projectWorkspacePaths = $derived.by(() => new Set(projectWorkspaceEntries.map((file) => file.relativePath)));
	const changedProjectWorkspacePaths = $derived.by(() =>
		Object.keys(projectWorkspaceContents).filter(
			(relativePath) => projectWorkspaceContents[relativePath] !== loadedProjectWorkspaceContents[relativePath]
		)
	);

	const composeYamlName = $derived(extractComposeYamlName(inputs.composeContent.value));
	// The compose file's top-level `name:` is authoritative; surface it as the
	// effective name without writing to form state reactively.
	const effectiveName = $derived(composeYamlName ?? inputs.name.value);
	const nameHasChanges = $derived(!composeYamlName && inputs.name.value !== serverName);
	const projectHasManagedVolumes = $derived(
		[inputs.composeContent.value, inputs.overrideContent.value, ...Object.values(includeFilesState)].some(
			composeMayRenameManagedVolumes
		)
	);

	const gitOwnsFiles = $derived(!!project?.gitOpsManagedBy && project.gitOpsSyncMode !== 'bidirectional');
	const gitSyncsBothWays = $derived(!!project?.gitOpsManagedBy && project.gitOpsSyncMode === 'bidirectional');
	const nameDisabledMessage = $derived.by(() => {
		if (composeYamlName) return m.compose_project_name_defined_in_yaml();
		if (gitSyncsBothWays) return m.project_name_locked_git();
		return undefined;
	});
	let hasBuildDirective = $derived(!!project?.hasBuildDirective);

	let canEditName = $derived(
		canUpdateProject &&
			!isDiscovered &&
			!project?.isArchived &&
			!project?.gitOpsManagedBy &&
			!isLoading.saving &&
			!composeYamlName &&
			project?.status !== 'running' &&
			project?.status !== 'partially running'
	);
	let canEditCompose = $derived(
		canUpdateProject && !isDiscovered && !project?.isArchived && !gitOwnsFiles && !composeActionsBlocked
	);
	let canEditOverride = $derived(
		canUpdateProject && !isDiscovered && !project?.isArchived && !gitOwnsFiles && !composeActionsBlocked
	);
	let canEditEnv = $derived(canUpdateProject && !isDiscovered && !project?.isArchived && !configurationError);
	let canEditProjectWorkspace = $derived(canUpdateProject && !isDiscovered && !project?.isArchived);
	let composeFileName = $derived(project?.composeFileName || 'compose.yaml');
	let composeFiles = $derived(project?.composeFiles ?? []);
	let overrideEditorRequested = $state(false);
	let overrideExists = $derived(!!project?.overrideFileName);
	let overrideFileName = $derived(
		restoredRevision?.overrideFileName || project?.overrideFileName || 'compose.override.yaml'
	);
	let overrideActive = $derived((overrideExists && !removeOverride) || overrideEditorRequested);
	const canRestore = $derived(canEditCompose && !isLoading.saving && !!expectedComposeHash);
	const gitProjectUrl = $derived(gitOpsProjectUrl(lifecycleSync));
	const gitComposeEditUrl = $derived(gitOpsComposeEditUrl(lifecycleSync));
	const gitOverrideEditUrl = $derived(gitOpsFileEditUrl(lifecycleSync, overrideFileName));
	let envEditorRequested = $state(false);
	let envExists = $derived(!!project?.envFileExists);
	let envActive = $derived(envExists || envEditorRequested);
	let canRemoveEnv = $derived(canEditEnv && !gitOwnsFiles);
	const creatableManagedRootNames = $derived(
		new Set([
			...(canEditEnv && !envActive ? ['.env'] : []),
			...(canEditOverride && !overrideActive ? [overrideFileName] : [])
		])
	);

	const overrideWorkspaceRows = $derived.by(() => {
		if (overrideActive) {
			return [
				{
					key: 'override',
					label: overrideFileName,
					iconClass: 'text-purple',
					locked: true,
					menuItems: [
						{
							visible: canEditOverride,
							id: 'remove',
							label: m.compose_override_remove(),
							icon: TrashIcon,
							destructive: true,
							onSelect: () => confirmRemoveFile(overrideFileName, handleRemoveOverride)
						}
					].filter((item) => item.visible)
				}
			];
		}
		return [];
	});
	const envWorkspaceRows = $derived.by(() => {
		if (envActive) {
			return [
				{
					key: 'env',
					label: '.env',
					iconClass: 'text-success',
					menuItems: [
						{
							visible: canRemoveEnv,
							id: 'remove',
							label: m.common_delete(),
							icon: TrashIcon,
							destructive: true,
							onSelect: () => confirmRemoveFile('.env', handleRemoveEnv)
						}
					].filter((item) => item.visible)
				}
			];
		}
		return [];
	});
	const projectWorkspaceRootMenuItems = $derived(
		[
			{
				visible: canEditOverride && !overrideActive,
				id: 'add-override',
				label: m.compose_override_add(),
				icon: CreateFileIcon,
				onSelect: handleAddOverride
			},
			{
				visible: canEditEnv && !envActive,
				id: 'add-env',
				label: m.add_env_file(),
				icon: CreateFileIcon,
				onSelect: handleAddEnv
			}
		].filter((item) => item.visible)
	);
	const projectWorkspaceLeadingRows = $derived([
		{
			key: 'compose',
			label: composeFileName,
			iconClass: 'text-info',
			locked: true
		},
		...overrideWorkspaceRows,
		...envWorkspaceRows
	]);
	let projectRunning = $derived(
		!!project &&
			(Number(project.runningCount) > 0 ||
				project.status === 'running' ||
				project.status === 'partially running' ||
				project.status === 'deploying' ||
				project.status === 'restarting')
	);
	let archiveRequiresStopped = $derived(!!project && !project.isArchived && projectRunning);

	let autoScrollProjectLogs = $state(true);

	type ProjectTab = 'services' | 'metrics' | 'compose' | 'backup' | 'backups' | 'logs';
	let selectedTab = $state<ProjectTab>(untrack(() => (initialProject.isDiscovered ? 'services' : 'compose')));
	const openedTabs = new SvelteSet<ProjectTab>();
	let userSelectedTabProjectId: string | null = null;
	let composeOpen = $state(true);
	let composeDiffOpen = $state(false);
	let envOpen = $state(true);
	let overrideOpen = $state(false);
	let overrideOutlineOpen = $state(false);
	let overrideDiffOpen = $state(false);
	let overrideCommandPaletteOpen = $state(false);
	let includeFilesPanelStates = $state<Record<string, boolean>>({});
	let selectedFilePreference = $state<'compose' | 'env' | 'override' | string>('compose');
	let openTabsPreference = $state.raw<string[]>(['compose']);
	let treeOutlineOpen = $state(false);
	let treeDiffOpen = $state(false);
	let treeCommandPaletteOpen = $state(false);
	let layoutMode = $state<ProjectEditorLayoutMode>('classic');
	let selectedIncludeTabPreference = $state<string | null>(null);
	let treePaneWidth = $state<number | null>(null);
	let composeSplitWidth = $state<number | null>(null);
	const minComposePaneWidth = 360;
	const minEnvPaneWidth = 280;

	let composeHasErrors = $state(false);
	let overrideHasErrors = $state(false);
	let envHasErrors = $state(false);
	let includeFilesHasErrors = $state<Record<string, boolean>>({});
	let projectWorkspaceHasErrors = $state<Record<string, boolean>>({});
	let composeValidationReady = $state(false);
	let overrideValidationReady = $state(false);
	let envValidationReady = $state(false);
	let includeFilesValidationReady = $state<Record<string, boolean>>({});
	let projectWorkspaceValidationReady = $state<Record<string, boolean>>({});
	const includeFilePaths = $derived.by(() => new Set((project?.includeFiles ?? []).map((file) => file.relativePath)));
	const directoryFilePaths = $derived.by(() => new Set(projectWorkspaceEntries.map((file) => file.relativePath)));
	const lifecycleFilePath = $derived.by(() => {
		const scriptPath = lifecycleSync?.preDeployScriptPath;
		if (hasLifecycleHook && scriptPath && directoryFilePaths.has(scriptPath)) {
			return scriptPath;
		}
		return undefined;
	});
	const selectedFile = $derived.by(() => {
		const current = selectedFilePreference;
		if (current === 'override') return overrideActive ? 'override' : 'compose';
		if (current === 'env') return envActive ? 'env' : 'compose';
		if (current === 'compose') return current;
		if (current.startsWith('file:')) {
			const relativePath = current.slice(5);
			return projectWorkspacePaths.has(relativePath) ? current : 'compose';
		}
		if (current.startsWith('dir:')) {
			return directoryFilePaths.has(current.slice(4)) ? current : 'compose';
		}
		return includeFilePaths.has(current) ? current : 'compose';
	});
	const selectedProjectWorkspacePath = $derived(selectedFile.startsWith('file:') ? selectedFile.slice(5) : '');
	const selectedProjectWorkspaceEntry = $derived.by(() => {
		if (!selectedProjectWorkspacePath) {
			return undefined;
		}
		return projectWorkspaceEntries.find((file) => file.relativePath === selectedProjectWorkspacePath);
	});
	const selectedProjectWorkspaceMetadata = $derived(
		selectedProjectWorkspacePath ? projectWorkspaceFileMetadata[selectedProjectWorkspacePath] : undefined
	);
	const openTabs = $derived.by(() => {
		const valid = openTabsPreference.filter((key) => {
			if (key === 'compose') return true;
			if (key === 'env') return envActive;
			// Drop a lingering override tab once the override is gone (e.g. deleted
			// via a blank save) and no add is in progress.
			if (key === 'override') return overrideActive;
			if (!key.startsWith('file:')) return false;
			const entry = projectWorkspaceEntries.find((file) => file.relativePath === key.slice(5));
			return !!entry && !entry.isDirectory;
		});
		return valid.length > 0 ? valid : ['compose'];
	});
	const activeTreeTab = $derived(openTabs.includes(selectedFile) ? selectedFile : (openTabs[0] ?? 'compose'));
	const treeTabIconClass: Record<string, string> = {
		compose: 'text-info',
		override: 'text-purple',
		env: 'text-success'
	};
	const treeTabs = $derived(
		openTabs.map((key) => ({
			key,
			label: treeTabLabel(key),
			title: treeTabTitle(key),
			iconClass: treeTabIconClass[key] ?? 'text-muted-foreground',
			pending: treeTabPending(key)
		}))
	);
	const selectedIncludeTab = $derived.by(() => {
		if (!selectedIncludeTabPreference) return null;
		if (includeFilePaths.has(selectedIncludeTabPreference)) return selectedIncludeTabPreference;
		if (directoryFilePaths.has(selectedIncludeTabPreference)) return selectedIncludeTabPreference;
		return null;
	});
	let composeHasChanges = $derived(inputs.composeContent.value !== serverComposeContent);
	let overrideHasChanges = $derived(
		removeOverride ||
			inputs.overrideContent.value !== serverOverrideContent ||
			(overrideActive &&
				!!restoredRevision?.overrideFileName &&
				restoredRevision.overrideFileName !== project?.overrideFileName)
	);
	let envHasChanges = $derived(!configurationError && inputs.envContent.value !== serverEnvContent);
	let changedIncludeFilePaths = $derived.by(() =>
		Object.keys(includeFilesState).filter(
			(relativePath) => includeFilesState[relativePath] !== serverIncludeFiles[relativePath]
		)
	);
	const dirtyFileKeys = $derived(
		new Set([
			...(composeHasChanges ? ['compose'] : []),
			...(overrideHasChanges ? ['override'] : []),
			...(envHasChanges ? ['env'] : []),
			...changedIncludeFilePaths.map((relativePath) => `file:${relativePath}`),
			...changedProjectWorkspacePaths.map((relativePath) => `file:${relativePath}`)
		])
	);
	let hasChanges = $derived(nameHasChanges || dirtyFileKeys.size > 0 || projectWorkspaceChanges.length > 0);
	const leaveGuard = useUnsavedChangesGuard(() => hasChanges);

	const validateOverride = $derived(overrideHasChanges && !!inputs.overrideContent.value.trim());
	const overrideVisible = $derived(layoutMode === 'tree' ? activeTreeTab === 'override' : overrideOpen);
	let hasAnyErrors = $derived(
		(composeHasChanges && (!composeValidationReady || composeHasErrors)) ||
			(validateOverride && (!overrideValidationReady || overrideHasErrors)) ||
			(envHasChanges && (!envValidationReady || envHasErrors)) ||
			changedIncludeFilePaths.some(
				(relativePath) => !includeFilesValidationReady[relativePath] || !!includeFilesHasErrors[relativePath]
			)
	);

	let canSave = $derived(
		canUpdateProject && !project?.isArchived && hasChanges && !hasAnyErrors && !composeActionsBlocked
	);

	const tabItems: TabItem[] = $derived(
		isDiscovered
			? [
					{
						value: 'services',
						label: m.services(),
						icon: LayersIcon,
						badge: project?.serviceCount
					}
				]
			: [
					{ value: 'compose', label: m.common_configuration(), icon: SettingsIcon },
					{
						value: 'services',
						label: m.services(),
						icon: LayersIcon,
						badge: project?.serviceCount
					},
					{
						value: 'metrics',
						label: m.containers_nav_metrics(),
						icon: StatsIcon
					},
					...(gitOwnsFiles ? [] : [{ value: 'backup', label: m.git(), icon: GitBranchIcon }]),
					{ value: 'backups', label: m.backups(), icon: BackupIcon }
				]
	);
	const validTabs = $derived(tabItems.map((tab) => tab.value as ProjectTab));

	let nameInputRef = $state<HTMLInputElement | null>(null);

	type ComposeUIPrefs = {
		tab: ProjectTab;
		composeOpen: boolean;
		overrideOpen: boolean;
		envOpen: boolean;
		autoScroll: boolean;
		layoutMode: ProjectEditorLayoutMode;
		layoutPreference?: NonNullable<UserPreferences['defaultProjectEditorLayout']>;
		selectedFile?: 'compose' | 'env' | 'override' | string;
		openTabs?: string[];
	};

	type RebaseEditorDraftOptions = {
		preserveEditableDrafts?: boolean;
		preserveProjectWorkspaceContents?: boolean;
		clearLoadedFileCache?: boolean;
	};

	type RefreshProjectDetailsOptions = RebaseEditorDraftOptions & {
		forceRebaseDraft?: boolean;
	};

	const defaultComposeUIPrefs: ComposeUIPrefs = {
		tab: 'compose',
		composeOpen: true,
		overrideOpen: false,
		envOpen: true,
		autoScroll: true,
		layoutMode: 'classic',
		selectedFile: 'compose',
		openTabs: ['compose']
	};

	let prefs: PersistedState<ComposeUIPrefs> | null = null;
	let lastPrefsProjectId = $state<string | null>(null);
	const urlTab = useUrlTab<ProjectTab>({
		validTabs: () => validTabs,
		defaultTab: () => selectedTab,
		ready: () => lastPrefsProjectId === project?.id
	});

	function selectProjectTab(value: string) {
		if (!project) return;
		userSelectedTabProjectId = project.id;
		openedTabs.add(selectedTab);
		selectedTab = value as ProjectTab;
		urlTab.select(value);
		persistPrefs();
	}

	function ensureIncludeFileUiState(relativePath: string) {
		if (includeFilesPanelStates[relativePath] === undefined) {
			includeFilesPanelStates = {
				...includeFilesPanelStates,
				[relativePath]: true
			};
		}
		if (includeFilesHasErrors[relativePath] === undefined) {
			includeFilesHasErrors = {
				...includeFilesHasErrors,
				[relativePath]: false
			};
		}
		if (includeFilesValidationReady[relativePath] === undefined) {
			includeFilesValidationReady = {
				...includeFilesValidationReady,
				[relativePath]: false
			};
		}
	}

	function ensureProjectWorkspaceUiState(relativePath: string) {
		if (projectWorkspaceHasErrors[relativePath] === undefined) {
			projectWorkspaceHasErrors = {
				...projectWorkspaceHasErrors,
				[relativePath]: false
			};
		}
		if (projectWorkspaceValidationReady[relativePath] === undefined) {
			projectWorkspaceValidationReady = {
				...projectWorkspaceValidationReady,
				[relativePath]: true
			};
		}
	}

	function getProjectIncludeFileContents(details: Project | null | undefined): Record<string, string> {
		return Object.fromEntries(
			(details?.includeFiles ?? []).flatMap((file) =>
				file.content === undefined ? [] : [[file.relativePath, file.content] as const]
			)
		);
	}

	function getDirtyIncludeDrafts(): Record<string, string> {
		return Object.fromEntries(
			Object.entries(includeFilesState).filter(
				([relativePath, content]) => content !== serverIncludeFiles[relativePath]
			)
		);
	}

	function clearLoadedProjectWorkspaceCache() {
		loadedIncludeFileContents = {};
		loadedDirectoryFileContents = {};
		loadedProjectWorkspaceContents = {};
		projectWorkspaceContents = {};
		projectWorkspaceLoadErrors = {};
		projectWorkspaceLoading = {};
		projectWorkspaceFileMetadata = {};
		projectWorkspaceFilePromises = {};
	}

	function rebaseEditorDraft(details: Project, options: RebaseEditorDraftOptions = {}) {
		const envDraft = inputs.envContent.value;
		const shouldPreserveEnvDraft = options.preserveEditableDrafts === true && envDraft !== serverEnvContent;
		const dirtyIncludeDrafts = options.preserveEditableDrafts === true ? getDirtyIncludeDrafts() : {};

		if (options.clearLoadedFileCache === true) {
			clearLoadedProjectWorkspaceCache();
		}

		const normalizedProject = withLoadedProjectIncludeContent(details);
		if (!normalizedProject) return;
		const savedProjectWorkspaceContents =
			options.preserveProjectWorkspaceContents === true
				? { ...projectWorkspaceContents }
				: { ...loadedProjectWorkspaceContents };

		expectedComposeHash = normalizedProject.composeHash;
		restoredRevision = undefined;
		removeOverride = false;
		overrideEditorRequested = false;
		inputs.name.value = normalizedProject.name || '';
		inputs.composeContent.value = normalizedProject.composeContent || '';
		inputs.overrideContent.value = normalizedProject.overrideContent || '';
		inputs.envContent.value = shouldPreserveEnvDraft ? envDraft : normalizedProject.envContent || '';
		projectWorkspaceChanges = [];
		projectWorkspaceContents = savedProjectWorkspaceContents;
		projectWorkspaceHasErrors = Object.fromEntries(
			Object.keys(savedProjectWorkspaceContents).map((relativePath) => [relativePath, false])
		);
		projectWorkspaceValidationReady = Object.fromEntries(
			Object.keys(savedProjectWorkspaceContents).map((relativePath) => [relativePath, true])
		);
		projectWorkspaceLoadErrors = {};
		projectWorkspaceLoading = {};

		const freshIncludeFiles = getProjectIncludeFileContents(normalizedProject);
		includeFilesState = {
			...freshIncludeFiles,
			...Object.fromEntries(
				Object.entries(dirtyIncludeDrafts).filter(([relativePath]) =>
					(normalizedProject.includeFiles ?? []).some((file) => file.relativePath === relativePath)
				)
			)
		};
	}

	function invalidateProjectListQueries(targetEnvId: string) {
		return Promise.all(
			listScopes([targetEnvId]).flatMap((scope) => [
				queryClient.invalidateQueries({
					queryKey: queryKeys.projects.listPrefix(scope)
				}),
				queryClient.invalidateQueries({
					queryKey: queryKeys.projects.statusCounts(scope)
				})
			])
		);
	}

	async function syncProjectQueries(updatedProject: Project) {
		const currentEnvId = envId;

		// The save response is slim (no directory walks), so merge it into the
		// cached detail instead of replacing it wholesale.
		queryClient.setQueryData(
			queryKeys.projects.detail(currentEnvId, updatedProject.id),
			(old: Project | undefined) => ({
				...old,
				...updatedProject,
				jobs: updatedProject.jobs,
				overrideFileName: updatedProject.overrideFileName,
				overrideContent: updatedProject.overrideContent
			})
		);
		await invalidateProjectListQueries(currentEnvId);
	}

	const checkProjectUpdatesMutation = createMutation(() => ({
		mutationKey: queryKeys.projects.detailCheckUpdates(envId, projectId),
		mutationFn: () => projectService.checkUpdates(projectId, envId),
		onSuccess: async (result) => {
			const currentEnvId = envId;
			summarizeUpdateCheckResult(result);
			await Promise.all([refreshProjectDetails(), invalidateProjectListQueries(currentEnvId)]);
		},
		onError: (error) => {
			toast.error(m.containers_check_updates_failed(), { description: extractApiErrorMessage(error) });
		}
	}));

	function initializeProjectPreferences() {
		if (!project?.id) return;
		if (lastPrefsProjectId === project.id) return;

		const prefsStorageKey = `arcane.compose.ui:${project.id}`;
		const hadStoredPrefs = sessionStorage.getItem(prefsStorageKey) !== null;
		const layoutPreference = projectEditorLayoutPreference();

		lastPrefsProjectId = project.id;
		prefs = new PersistedState<ComposeUIPrefs>(prefsStorageKey, defaultComposeUIPrefs, {
			storage: 'session',
			syncTabs: false
		});
		const cur = prefs.current ?? {};
		const userSelectedTabForProject = userSelectedTabProjectId === project.id;
		const requestedTab = (page.shallow?.url ?? page.url).searchParams.get('tab');
		const urlTabValue = validTabs.find((tab) => tab === requestedTab);
		if (!userSelectedTabForProject) {
			selectedTab = urlTabValue ?? cur.tab ?? defaultComposeUIPrefs.tab;
			// Logs merged into the services tab (#3367): honor legacy ?tab=logs deep
			// links and stored prefs by landing on services (logs render alongside).
			if (requestedTab === 'logs' || !validTabs.includes(selectedTab)) {
				selectedTab = 'services';
			}
		}
		composeOpen = cur.composeOpen ?? defaultComposeUIPrefs.composeOpen;
		// Expanding the override collapses the compose editor (accordion), so the
		// override defaults to collapsed to keep compose primary on load.
		overrideOpen = cur.overrideOpen ?? false;
		envOpen = cur.envOpen ?? defaultComposeUIPrefs.envOpen;
		autoScrollProjectLogs = cur.autoScroll ?? defaultComposeUIPrefs.autoScroll;
		selectedFilePreference = cur.selectedFile ?? defaultComposeUIPrefs.selectedFile ?? 'compose';
		openTabsPreference = [selectedFilePreference];
		if (cur.openTabs && cur.openTabs.length > 0) openTabsPreference = cur.openTabs;
		if (!project.isDiscovered) {
			projectWorkspaceFolders.reveal(
				[...openTabsPreference, selectedFilePreference]
					.filter((key) => key.startsWith('file:') || key.startsWith('dir:'))
					.map((key) => key.slice(key.indexOf(':') + 1))
			);
		}

		// Stored layout only counts when saved under the account default still in effect (legacy prefs count as auto).
		const defaultMode = resolveProjectEditorLayout('tree');
		const storedLayoutValid = hadStoredPrefs && (cur.layoutPreference ?? 'auto') === layoutPreference;
		layoutMode = storedLayoutValid ? (cur.layoutMode ?? defaultMode) : defaultMode;
		// PersistedState seeds storage with the defaults on first mount; persist the
		// resolved state so the resolved layout survives the next visit.
		if (!storedLayoutValid || userSelectedTabForProject) {
			persistPrefs();
		}
		if (!project.isDiscovered) {
			loadSelectedProjectWorkspaceFiles();
		}
	}

	afterNavigate(initializeProjectPreferences);

	function confirmProjectVolumeRename(oldName: string, newName: string): Promise<boolean> {
		return new Promise((resolve) => {
			openConfirmDialog({
				title: m.rename_project(),
				message: m.rename_project_volumes_warning({ oldName, newName }),
				confirm: {
					label: m.rename(),
					button: 'edit',
					action: () => resolve(true)
				},
				onCancel: () => resolve(false)
			});
		});
	}

	function restoreToEditor(revision: ProjectRevisionDetail) {
		if (!canRestore || !revision.restoreSupported) return;
		function applyRevision() {
			if (!canRestore) return;
			if (inputs.composeContent.value !== revision.composeContent) composeValidationReady = false;
			inputs.composeContent.value = revision.composeContent;
			inputs.overrideContent.value = revision.overrideContent ?? '';
			removeOverride = overrideExists && revision.overrideFileName === null;
			overrideEditorRequested = !overrideExists && revision.overrideFileName !== null;
			restoredRevision = { id: revision.id, overrideFileName: revision.overrideFileName };
			if (!composeHasChanges && !overrideHasChanges) restoredRevision = undefined;
			overrideValidationReady = false;
			treeDiffOpen = false;
			composeDiffOpen = false;
			overrideDiffOpen = false;
			overrideOpen = false;
			composeOpen = true;
			openFileTab('compose');
			historyOpen = false;
		}
		if (!composeHasChanges && !overrideHasChanges) {
			applyRevision();
			return;
		}
		openConfirmDialog({
			title: m.replace_unsaved_changes(),
			message: m.replace_compose_changes_description(),
			confirm: { label: m.restore_to_editor(), button: 'edit', action: applyRevision }
		});
	}

	async function saveProjectConfiguration(projectUpdate: ProjectEdit) {
		const updatedProject = await projectService.updateProject(projectId, projectUpdate, envId);
		rebaseEditorDraft(updatedProject, {
			preserveProjectWorkspaceContents: true
		});
		await syncProjectQueries(updatedProject);
		await queryClient.invalidateQueries({ queryKey: queryKeys.projects.revisions(envId, projectId) });
		toast.success(
			m.common_update_success({ resource: m.project() }),
			activityToastOptions(extractActivityId(updatedProject))
		);
	}

	async function handleSaveChanges(): Promise<boolean> {
		if (!project) return false;
		if (!hasChanges) return true;
		if (project.isArchived) {
			toast.error(m.projects_archive_edit_blocked());
			return false;
		}
		if (hasAnyErrors) {
			toast.error(m.templates_validation_error());
			return false;
		}

		// File contents are sent exactly as edited, so an unchanged file still matches the server copy.
		const composeContent = inputs.composeContent.value;
		const envContent = inputs.envContent.value;
		const overrideContent = inputs.overrideContent.value;
		let editedFields: ProjectEdit = { envContent };
		if (!gitOwnsFiles) {
			// The compose file's name replaces an unsaved rename, which is locked by now and could block the save.
			if (composeYamlName) form.setValue('name', serverName);
			const validated = form.validate();
			if (!validated) return false;
			editedFields = {
				name: composeYamlName ?? (nameHasChanges ? validated.name : serverName),
				composeContent,
				envContent,
				overrideContent
			};
		}
		const projectUpdate: ProjectEdit = changedFields<ProjectEdit, keyof ProjectEdit>(
			{
				name: serverName,
				composeContent: serverComposeContent,
				envContent: serverEnvContent,
				overrideContent: serverOverrideContent
			},
			editedFields
		);
		if (!gitOwnsFiles && (composeHasChanges || overrideHasChanges)) {
			projectUpdate.expectedComposeHash = expectedComposeHash;
			if (restoredRevision) {
				projectUpdate.restoreRevisionId = restoredRevision.id;
				projectUpdate.composeContent = composeContent;
			}
			if (removeOverride && expectedComposeHash) {
				projectUpdate.removeOverride = true;
				delete projectUpdate.overrideContent;
			} else if (overrideHasChanges) {
				projectUpdate.overrideContent = overrideContent;
			}
		}
		if (projectUpdate.name !== undefined && projectHasManagedVolumes) {
			const confirmed = await confirmProjectVolumeRename(serverName, projectUpdate.name);
			if (!confirmed) {
				if (!composeYamlName && inputs.name.value !== serverName) {
					inputs.name.value = serverName;
				}
				return false;
			}
		}
		const workspaceUpdate = buildWorkspaceMultipartUpdate(
			projectWorkspaceChanges,
			{ ...projectWorkspaceContents, ...includeFilesState },
			{ ...loadedProjectWorkspaceContents, ...loadedIncludeFileContents },
			projectWorkspaceStagedFiles,
			projectWorkspaceStagedUploadedText
		);
		const workspaceChanged = workspaceUpdate.fileChanges.length > 0;
		isLoading.saving = true;
		try {
			if (workspaceChanged) {
				const workspaceSaved = await tryCatch(
					projectWorkspaceService.updateWorkspace(
						projectId,
						{ fileChanges: workspaceUpdate.fileChanges },
						workspaceUpdate.files,
						envId
					)
				);
				if (workspaceSaved.error !== null) {
					toast.error(workspaceSaved.error.message || m.common_save_failed());
					return false;
				}
				projectWorkspaceFolders.keepSaved(projectWorkspaceEntries);

				loadedProjectWorkspaceContents = {
					...loadedProjectWorkspaceContents,
					...projectWorkspaceContents
				};
				loadedIncludeFileContents = {
					...loadedIncludeFileContents,
					...Object.fromEntries(
						changedIncludeFilePaths.flatMap((relativePath) => {
							const content = includeFilesState[relativePath];
							return content === undefined ? [] : [[relativePath, content] as const];
						})
					)
				};
				projectWorkspaceChanges = [];
				projectWorkspaceStagedFiles = {};
				projectWorkspaceStagedUploadedText = {};
				await queryClient.invalidateQueries({ queryKey: queryKeys.projects.workspace(envId, projectId) });
			}

			const updated = await tryCatch(saveProjectConfiguration(projectUpdate));
			if (updated.error !== null) {
				let message = updated.error.message || m.common_save_failed();
				if (workspaceChanged) {
					message = m.projects_workspace_saved_configuration_failed({ error: message });
				}
				toast.error(message);
				return false;
			}
			return true;
		} finally {
			isLoading.saving = false;
		}
	}

	function saveNameIfChanged() {
		if (project?.isArchived) return;
		if (!nameHasChanges) {
			inputs.name.error = null;
			return;
		}
		if (!form.validate()) return;
		handleSaveChanges();
	}

	async function handleArchiveToggle() {
		if (!project) return;
		const archiving = !project.isArchived;
		if (archiving && archiveRequiresStopped) {
			toast.error(m.projects_archive_requires_stopped());
			return;
		}

		isLoading.archiving = true;
		try {
			const result = await tryCatch(
				archiving
					? projectService.archiveProject(project.id, envId)
					: projectService.unarchiveProject(project.id, envId)
			);
			await handleApiResultWithCallbacks({
				result,
				message: archiving ? m.compose_archive_failed() : m.compose_unarchive_failed(),
				onSuccess: async () => {
					toast.success(archiving ? m.compose_archive_success() : m.compose_unarchive_success());
					await refreshProjectDetails();
					await invalidateProjectListQueries(envId);
				}
			});
		} finally {
			isLoading.archiving = false;
		}
	}

	function persistPrefs() {
		if (!prefs) return;
		prefs.current = {
			tab: selectedTab,
			composeOpen,
			overrideOpen,
			envOpen,
			autoScroll: autoScrollProjectLogs,
			layoutMode,
			layoutPreference: projectEditorLayoutPreference(),
			selectedFile,
			openTabs
		};
	}

	type ProjectWorkspaceSource = 'include' | 'directory' | 'workspace';

	function getProjectWorkspaceCacheKey(projectId: string, kind: ProjectWorkspaceSource, relativePath: string): string {
		return `${projectId}:${kind}:${relativePath}`;
	}

	function updateLoadedProjectWorkspaceSource(kind: ProjectWorkspaceSource, relativePath: string, content: string) {
		if (kind === 'include') {
			ensureIncludeFileUiState(relativePath);
			if (loadedIncludeFileContents[relativePath] !== content) {
				loadedIncludeFileContents = {
					...loadedIncludeFileContents,
					[relativePath]: content
				};
			}
			if (includeFilesState[relativePath] === undefined) {
				includeFilesState = {
					...includeFilesState,
					[relativePath]: content
				};
			}
			return;
		}

		if (loadedDirectoryFileContents[relativePath] === content) return;
		loadedDirectoryFileContents = {
			...loadedDirectoryFileContents,
			[relativePath]: content
		};
	}

	function updateLoadedProjectWorkspaceFile(relativePath: string, content: string) {
		ensureProjectWorkspaceUiState(relativePath);
		loadedProjectWorkspaceContents = {
			...loadedProjectWorkspaceContents,
			[relativePath]: content
		};
		if (projectWorkspaceContents[relativePath] === undefined) {
			projectWorkspaceContents = {
				...projectWorkspaceContents,
				[relativePath]: content
			};
		}
		projectWorkspaceLoadErrors = removeWorkspaceFileRecord(projectWorkspaceLoadErrors, relativePath);
	}

	function getProjectWorkspaceFileResource(
		kind: 'workspace',
		relativePath: string
	): WorkspaceFileContent | Promise<WorkspaceFileContent>;
	function getProjectWorkspaceFileResource(
		kind: 'include' | 'directory',
		relativePath: string
	): ProjectIncludeFile | Promise<ProjectIncludeFile>;
	function getProjectWorkspaceFileResource(
		kind: ProjectWorkspaceSource,
		relativePath: string
	): ProjectIncludeFile | WorkspaceFileContent | Promise<ProjectIncludeFile | WorkspaceFileContent> {
		const currentProjectId = project?.id;
		if (!currentProjectId) {
			throw new Error(m.projects_workspace_not_loaded());
		}
		if (kind === 'include') {
			ensureIncludeFileUiState(relativePath);
		} else if (kind === 'workspace') {
			ensureProjectWorkspaceUiState(relativePath);
			if (projectWorkspaceContents[relativePath] !== undefined) {
				return (
					projectWorkspaceFileMetadata[relativePath] ?? {
						path: relativePath,
						relativePath,
						name: workspaceFileBasename(relativePath),
						size: projectWorkspaceContents[relativePath].length,
						mimeType: 'text/plain',
						content: projectWorkspaceContents[relativePath],
						editable: true
					}
				);
			}
		}

		let targetFile;
		if (kind === 'include') {
			targetFile = project?.includeFiles?.find((file) => file.relativePath === relativePath);
		} else {
			targetFile = projectWorkspaceEntries.find((file) => file.relativePath === relativePath);
		}

		if (!targetFile) {
			throw new Error(m.workspace_file_not_found());
		}

		if (targetFile.content !== undefined) {
			if (kind === 'workspace') {
				const workspaceTarget = targetFile as WorkspaceDisplayEntry;
				updateLoadedProjectWorkspaceFile(relativePath, workspaceTarget.content ?? '');
				return {
					path: workspaceTarget.path,
					relativePath,
					name: workspaceTarget.name,
					size: workspaceTarget.size,
					mimeType: workspaceTarget.mimeType ?? 'text/plain',
					content: workspaceTarget.content ?? '',
					editable: workspaceTarget.editable !== false,
					readOnlyReason:
						workspaceTarget.readOnlyReason === 'restore_pending' ? undefined : workspaceTarget.readOnlyReason
				};
			} else {
				updateLoadedProjectWorkspaceSource(kind, relativePath, targetFile.content ?? '');
			}
			return targetFile;
		}

		const serverPath =
			kind === 'workspace' ? workspaceFileServerPath(projectWorkspaceChanges, relativePath) : relativePath;
		if (serverPath === null) {
			throw new Error(m.workspace_file_not_found());
		}
		const requestKey = getProjectWorkspaceCacheKey(currentProjectId, kind, serverPath);
		const existingPromise = projectWorkspaceFilePromises[requestKey];
		if (existingPromise) {
			return existingPromise;
		}

		const requestedEnvId = envId;
		const pendingFiles = projectWorkspaceFilePromises;
		const fetchWorkspaceFile = async () => {
			const file = await projectWorkspaceService.getWorkspaceFile(currentProjectId, serverPath, requestedEnvId);
			if (
				kind !== 'workspace' &&
				currentProjectId === projectId &&
				requestedEnvId === envId &&
				pendingFiles === projectWorkspaceFilePromises
			) {
				updateLoadedProjectWorkspaceSource(kind, relativePath, file.content ?? '');
			}
			return file;
		};
		const promise = fetchWorkspaceFile().finally(() => {
			delete pendingFiles[requestKey];
		});

		projectWorkspaceFilePromises[requestKey] = promise;

		return promise;
	}

	function isWorkspaceDirectoryKey(key: string): boolean {
		if (!key.startsWith('file:')) return false;
		return projectWorkspaceEntries.find((file) => file.relativePath === key.slice(5))?.isDirectory === true;
	}

	function openFileTab(key: string) {
		// The file panel's bound UI-state entries must exist before mount; binding
		// an undefined entry to a $bindable-with-fallback prop throws props_invalid_value.
		if (key.startsWith('file:') && !isWorkspaceDirectoryKey(key)) {
			ensureProjectWorkspaceUiState(key.slice(5));
		}
		if (!isWorkspaceDirectoryKey(key) && !openTabsPreference.includes(key)) {
			openTabsPreference = [...openTabsPreference, key];
		}
		selectedFilePreference = key;
		if (layoutMode === 'tree') {
			persistPrefs();
		}
		loadSelectedProjectWorkspaceFiles();
	}

	function closeFileTab(key: string) {
		// Closing a not-yet-saved override tab cancels the add outright — there's
		// nothing on disk to keep, so the override reverts to the add affordance.
		if (key === 'override' && !overrideExists) {
			overrideEditorRequested = false;
			inputs.overrideContent.value = '';
		}
		if (key === 'env' && !envExists) {
			envEditorRequested = false;
			inputs.envContent.value = '';
		}
		const index = openTabs.indexOf(key);
		const remaining = openTabs.filter((tab) => tab !== key);
		openTabsPreference = openTabsPreference.filter((tab) => tab !== key);
		if (selectedFile === key) {
			selectedFilePreference = remaining[Math.min(Math.max(index - 1, 0), remaining.length - 1)] ?? 'compose';
		}
		persistPrefs();
		loadSelectedProjectWorkspaceFiles();
	}

	function treeTabLabel(key: string): string {
		if (key === 'compose') return composeFileName;
		if (key === 'override') return overrideFileName;
		if (key === 'env') return '.env';
		return workspaceFileBasename(key.startsWith('file:') ? key.slice(5) : key);
	}

	function treeTabTitle(key: string): string {
		if (key === 'compose') return composeFileName;
		if (key === 'override') return overrideFileName;
		if (key === 'env') return '.env';
		return key.startsWith('file:') ? key.slice(5) : key;
	}

	function treeTabPending(key: string): boolean {
		if (dirtyFileKeys.has(key)) return true;
		if (!key.startsWith('file:')) return false;
		const relativePath = key.slice(5);
		return projectWorkspaceEntries.find((file) => file.relativePath === relativePath)?.pending === true;
	}

	function selectProjectWorkspaceFile(key: string) {
		openFileTab(key);
	}

	function handleAddOverride() {
		removeOverride = false;
		overrideEditorRequested = true;
		overrideOpen = true;
		openFileTab('override');
	}

	async function handleRemoveOverride() {
		overrideEditorRequested = false;
		overrideOpen = false;
		const existed = overrideExists;
		removeOverride = existed;
		inputs.overrideContent.value = '';
		if (existed) {
			await handleSaveChanges();
		}
	}

	function handleAddEnv() {
		envEditorRequested = true;
		envOpen = true;
		openFileTab('env');
	}

	async function handleRemoveEnv() {
		envEditorRequested = false;
		const existed = envExists;
		inputs.envContent.value = '';
		if (existed) {
			await handleSaveChanges();
		}
	}

	function confirmRemoveFile(name: string, action: () => Promise<void>) {
		openConfirmDialog({
			title: m.delete_name({ name }),
			message: m.common_delete_confirm({ resource: name }),
			confirm: {
				label: m.common_delete(),
				destructive: true,
				action
			}
		});
	}

	async function loadProjectWorkspaceFile(kind: 'workspace' | 'include' | 'directory', relativePath: string) {
		const requestedProjectId = projectId;
		const requestedEnvId = envId;
		const pendingFiles = projectWorkspaceFilePromises;
		const requestedServerPath = workspaceFileServerPath(projectWorkspaceChanges, relativePath);
		if (
			kind === 'workspace' &&
			(!relativePath || projectWorkspaceContents[relativePath] !== undefined || projectWorkspaceLoading[relativePath])
		) {
			return;
		}

		projectWorkspaceLoading = {
			...projectWorkspaceLoading,
			[relativePath]: true
		};
		projectWorkspaceLoadErrors = removeWorkspaceFileRecord(projectWorkspaceLoadErrors, relativePath);

		const isStale = () =>
			requestedProjectId !== projectId ||
			requestedEnvId !== envId ||
			pendingFiles !== projectWorkspaceFilePromises ||
			requestedServerPath !== workspaceFileServerPath(projectWorkspaceChanges, relativePath);

		const applyProjectWorkspaceFile = async () => {
			if (kind !== 'workspace') {
				await getProjectWorkspaceFileResource(kind, relativePath);
				return;
			}
			const file = await getProjectWorkspaceFileResource(kind, relativePath);
			if (isStale()) return;
			projectWorkspaceFileMetadata = {
				...projectWorkspaceFileMetadata,
				[relativePath]: file
			};
			if (file.editable) updateLoadedProjectWorkspaceFile(relativePath, file.content ?? '');
		};

		try {
			const applied = await tryCatch(applyProjectWorkspaceFile());
			if (applied.error !== null && !isStale()) {
				projectWorkspaceLoadErrors = {
					...projectWorkspaceLoadErrors,
					[relativePath]: applied.error.message || String(applied.error)
				};
			}
		} finally {
			if (
				requestedProjectId === projectId &&
				requestedEnvId === envId &&
				pendingFiles === projectWorkspaceFilePromises
			) {
				projectWorkspaceLoading = removeWorkspaceFileRecord(projectWorkspaceLoading, relativePath);
			}
		}
	}

	function loadSelectedProjectWorkspaceFiles() {
		if (isDiscovered) return;
		const relativePath = selectedProjectWorkspacePath;
		if (
			relativePath &&
			selectedProjectWorkspaceEntry &&
			!selectedProjectWorkspaceEntry.isDirectory &&
			projectWorkspaceContents[relativePath] === undefined &&
			!projectWorkspaceFileMetadata[relativePath] &&
			!projectWorkspaceLoading[relativePath] &&
			projectWorkspaceLoadErrors[relativePath] === undefined
		) {
			void loadProjectWorkspaceFile('workspace', relativePath);
		}
		const sourcePath = selectedIncludeTab;
		if (!sourcePath || projectWorkspaceLoading[sourcePath] || projectWorkspaceLoadErrors[sourcePath] !== undefined)
			return;
		if (includeFilePaths.has(sourcePath)) {
			if (includeFilesState[sourcePath] === undefined) void loadProjectWorkspaceFile('include', sourcePath);
		} else if (loadedDirectoryFileContents[sourcePath] === undefined) {
			void loadProjectWorkspaceFile('directory', sourcePath);
		}
	}

	onMount(() => {
		if (data.globalVariablesError) {
			toast.error(m.common_load_failed({ resource: m.variables_title() }), { description: data.globalVariablesError });
		}
		let active = true;
		const cache = queryClient.getQueryCache();
		const loadAfterUpdate = async (referencesChanged: boolean) => {
			await tick();
			if (!active) return;
			if (referencesChanged) revealReferencedFolders();
			initializeProjectPreferences();
			loadSelectedProjectWorkspaceFiles();
		};
		const unsubscribe = cache.subscribe((event) => {
			if (event.type !== 'updated' || (event.action.type !== 'success' && event.action.type !== 'error')) return;
			const syncId = detailQuery.data.gitOpsManagedBy;
			const referencesChanged =
				matchQuery({ queryKey: queryKeys.projects.detail(envId, projectId), exact: true }, event.query) ||
				(!!syncId && matchQuery({ queryKey: queryKeys.gitOpsSyncs.detail(envId, syncId), exact: true }, event.query));
			if (referencesChanged || matchQuery({ queryKey: queryKeys.projects.workspace(envId, projectId) }, event.query)) {
				void loadAfterUpdate(referencesChanged);
			}
		});
		void loadAfterUpdate(true);
		return () => {
			active = false;
			unsubscribe();
		};
	});

	function remapProjectWorkspaceState(oldPath: string, newPath: string) {
		projectWorkspaceContents = remapWorkspaceFileRecord(projectWorkspaceContents, oldPath, newPath);
		loadedProjectWorkspaceContents = remapWorkspaceFileRecord(loadedProjectWorkspaceContents, oldPath, newPath);
		projectWorkspaceHasErrors = remapWorkspaceFileRecord(projectWorkspaceHasErrors, oldPath, newPath);
		projectWorkspaceValidationReady = remapWorkspaceFileRecord(projectWorkspaceValidationReady, oldPath, newPath);
		projectWorkspaceLoadErrors = remapWorkspaceFileRecord(projectWorkspaceLoadErrors, oldPath, newPath);
		projectWorkspaceLoading = removeWorkspaceFileRecord(projectWorkspaceLoading, oldPath);
		projectWorkspaceFileMetadata = remapWorkspaceFileRecord(projectWorkspaceFileMetadata, oldPath, newPath);
		projectWorkspaceStagedFiles = remapWorkspaceFileRecord(projectWorkspaceStagedFiles, oldPath, newPath);
		projectWorkspaceStagedUploadedText = remapWorkspaceFileRecord(projectWorkspaceStagedUploadedText, oldPath, newPath);
		includeFilesState = remapWorkspaceFileRecord(includeFilesState, oldPath, newPath);
		loadedIncludeFileContents = remapWorkspaceFileRecord(loadedIncludeFileContents, oldPath, newPath);
		includeFilesPanelStates = remapWorkspaceFileRecord(includeFilesPanelStates, oldPath, newPath);
		includeFilesHasErrors = remapWorkspaceFileRecord(includeFilesHasErrors, oldPath, newPath);
		includeFilesValidationReady = remapWorkspaceFileRecord(includeFilesValidationReady, oldPath, newPath);
		openTabsPreference = openTabsPreference.map((tab) => remapSelectedWorkspaceFileKey(tab, oldPath, newPath) ?? tab);
		const remappedSelection = remapSelectedWorkspaceFileKey(selectedFile, oldPath, newPath);
		if (remappedSelection) {
			selectedFilePreference = remappedSelection;
		}
		loadSelectedProjectWorkspaceFiles();
	}

	function removeProjectWorkspaceState(relativePath: string) {
		projectWorkspaceContents = removeWorkspaceFileRecord(projectWorkspaceContents, relativePath);
		loadedProjectWorkspaceContents = removeWorkspaceFileRecord(loadedProjectWorkspaceContents, relativePath);
		projectWorkspaceHasErrors = removeWorkspaceFileRecord(projectWorkspaceHasErrors, relativePath);
		projectWorkspaceValidationReady = removeWorkspaceFileRecord(projectWorkspaceValidationReady, relativePath);
		projectWorkspaceLoadErrors = removeWorkspaceFileRecord(projectWorkspaceLoadErrors, relativePath);
		projectWorkspaceLoading = removeWorkspaceFileRecord(projectWorkspaceLoading, relativePath);
		projectWorkspaceFileMetadata = removeWorkspaceFileRecord(projectWorkspaceFileMetadata, relativePath);
		projectWorkspaceStagedFiles = removeWorkspaceFileRecord(projectWorkspaceStagedFiles, relativePath);
		projectWorkspaceStagedUploadedText = removeWorkspaceFileRecord(projectWorkspaceStagedUploadedText, relativePath);
		includeFilesState = removeWorkspaceFileRecord(includeFilesState, relativePath);
		loadedIncludeFileContents = removeWorkspaceFileRecord(loadedIncludeFileContents, relativePath);
		includeFilesPanelStates = removeWorkspaceFileRecord(includeFilesPanelStates, relativePath);
		includeFilesHasErrors = removeWorkspaceFileRecord(includeFilesHasErrors, relativePath);
		includeFilesValidationReady = removeWorkspaceFileRecord(includeFilesValidationReady, relativePath);
		openTabsPreference = openTabsPreference.filter((tab) => !isWorkspaceFileSelectionUnder(tab, relativePath));
		if (isWorkspaceFileSelectionUnder(selectedFile, relativePath)) {
			selectedFilePreference = openTabs[0] ?? 'compose';
		}
		loadSelectedProjectWorkspaceFiles();
	}

	async function createProjectWorkspaceFile(parentPath: string, name: string, content = '', stagedFile?: File) {
		if (!parentPath && name === '.env' && canEditEnv && !envActive) {
			handleAddEnv();
			return;
		}
		if (!parentPath && name === overrideFileName && canEditOverride && !overrideActive) {
			handleAddOverride();
			return;
		}
		if (!(await projectWorkspaceFolders.load(parentPath))) return;
		const relativePath = planProjectWorkspaceFileCreate(projectWorkspacePaths, parentPath, name, composeFileName);
		if (!relativePath) return;
		projectWorkspaceChanges = [...projectWorkspaceChanges, { operation: 'create_file', relativePath }];
		projectWorkspaceContents = {
			...projectWorkspaceContents,
			[relativePath]: content
		};
		loadedProjectWorkspaceContents = {
			...loadedProjectWorkspaceContents,
			[relativePath]: content
		};
		if (stagedFile) {
			projectWorkspaceStagedFiles = {
				...projectWorkspaceStagedFiles,
				[relativePath]: stagedFile
			};
			projectWorkspaceStagedUploadedText = {
				...projectWorkspaceStagedUploadedText,
				[relativePath]: content
			};
		}
		projectWorkspaceFileMetadata = {
			...projectWorkspaceFileMetadata,
			[relativePath]: {
				path: relativePath,
				relativePath,
				name: workspaceFileBasename(relativePath),
				size: content.length,
				mimeType: stagedFile?.type || 'text/plain',
				content,
				editable: true
			}
		};
		projectWorkspaceLoadErrors = removeWorkspaceFileRecord(projectWorkspaceLoadErrors, relativePath);
		ensureProjectWorkspaceUiState(relativePath);
		openFileTab(`file:${relativePath}`);
	}

	async function uploadProjectWorkspaceFiles(parentPath: string, files: File[]): Promise<string | void> {
		const file = files[0];
		if (!file) return m.workspace_upload_file_required();
		const result = await readWorkspaceUpload(file, projectWorkspaceMaxFileSizeMb);
		if (result.error) return result.error;
		if (result.binary) {
			if (!(await projectWorkspaceFolders.load(parentPath))) return;
			const relativePath = planProjectWorkspaceFileCreate(
				projectWorkspacePaths,
				parentPath,
				file.name,
				composeFileName
			);
			if (!relativePath) return;
			projectWorkspaceChanges = [...projectWorkspaceChanges, { operation: 'create_file', relativePath }];
			projectWorkspaceStagedFiles = {
				...projectWorkspaceStagedFiles,
				[relativePath]: file
			};
			projectWorkspaceFileMetadata = {
				...projectWorkspaceFileMetadata,
				[relativePath]: {
					path: relativePath,
					relativePath,
					name: file.name,
					size: file.size,
					mimeType: file.type || 'application/octet-stream',
					editable: false,
					readOnlyReason: 'binary'
				}
			};
			projectWorkspaceLoadErrors = removeWorkspaceFileRecord(projectWorkspaceLoadErrors, relativePath);
			openFileTab(`file:${relativePath}`);
			return;
		}
		await createProjectWorkspaceFile(parentPath, file.name, result.content ?? '', file);
	}

	async function downloadProjectWorkspaceFile(relativePath: string) {
		const serverPath = workspaceFileServerPath(projectWorkspaceChanges, relativePath);
		if (serverPath === null) return;
		const downloaded = await tryCatch(projectWorkspaceService.downloadWorkspaceFile(projectId, serverPath, envId));
		if (downloaded.error !== null) {
			toast.error(downloaded.error.message || m.common_download_error());
		}
	}

	async function createProjectWorkspaceFolder(parentPath: string, name: string) {
		if (!(await projectWorkspaceFolders.load(parentPath))) return;
		const relativePath = planProjectWorkspaceFileCreate(projectWorkspacePaths, parentPath, name, composeFileName);
		if (!relativePath) return;
		projectWorkspaceChanges = [...projectWorkspaceChanges, { operation: 'create_folder', relativePath }];
		selectedFilePreference = `file:${relativePath}`;
	}

	function renameProjectWorkspaceFile(relativePath: string, newName: string) {
		const plan = planProjectWorkspaceFileRename(projectWorkspacePaths, relativePath, newName, composeFileName);
		if (!plan) return;
		projectWorkspaceChanges = [
			...projectWorkspaceChanges,
			{ operation: 'rename', relativePath, newName: plan.newName }
		];
		remapProjectWorkspaceState(relativePath, plan.newPath);
	}

	async function moveProjectWorkspaceFile(relativePath: string, newParentPath: string) {
		if (!(await projectWorkspaceFolders.load(newParentPath))) return;
		const entry = projectWorkspaceEntries.find((file) => file.relativePath === relativePath);
		const newPath = planWorkspaceFileMove(entry, projectWorkspacePaths, relativePath, newParentPath);
		if (!newPath) return;
		projectWorkspaceChanges = [...projectWorkspaceChanges, { operation: 'move', relativePath, newParentPath }];
		remapProjectWorkspaceState(relativePath, newPath);
	}

	async function deleteProjectWorkspaceFile(relativePath: string) {
		const entry = projectWorkspaceEntries.find((file) => file.relativePath === relativePath);
		if (!entry) return;
		if (
			projectWorkspaceChanges.some(
				(change) =>
					(change.operation === 'rename' || change.operation === 'move') &&
					(entry.pending || workspaceFilePathMatches(change.relativePath, relativePath))
			)
		) {
			projectWorkspaceChanges = [
				...projectWorkspaceChanges,
				{ operation: 'delete', relativePath, recursive: entry.isDirectory }
			];
			removeProjectWorkspaceState(relativePath);
			return;
		}
		if (
			projectWorkspaceChanges.some(
				(change) =>
					(change.operation === 'create_file' || change.operation === 'create_folder') &&
					workspaceFilePathMatches(relativePath, change.relativePath)
			)
		) {
			projectWorkspaceChanges = projectWorkspaceChanges.filter(
				(change) => !workspaceFilePathMatches(change.relativePath, relativePath)
			);
			removeProjectWorkspaceState(relativePath);
			return;
		}
		const environmentId = envId;
		const result = await tryCatch(
			projectWorkspaceService.updateWorkspace(
				projectId,
				{ fileChanges: [{ operation: 'delete', relativePath, recursive: entry.isDirectory }] },
				[],
				environmentId
			)
		);
		if (result.error !== null) {
			toast.error(m.common_delete_failed({ resource: entry.name }), {
				description: extractApiErrorMessage(result.error)
			});
			return;
		}
		projectWorkspaceFolders.forget(relativePath);
		projectWorkspaceChanges = projectWorkspaceChanges.filter(
			(change) => !workspaceFilePathMatches(change.relativePath, relativePath)
		);
		removeProjectWorkspaceState(relativePath);
		toast.success(m.common_delete_success({ resource: entry.name }), activityToastOptions(result.data.activityId));
		await queryClient.invalidateQueries({ queryKey: queryKeys.projects.workspace(environmentId, projectId) });
	}

	function toggleIncludeFileTab(relativePath: string) {
		ensureIncludeFileUiState(relativePath);
		if (selectedIncludeTab === relativePath) selectedIncludeTabPreference = null;
		else selectedIncludeTabPreference = relativePath;
		loadSelectedProjectWorkspaceFiles();
	}

	const allComposeContents = $derived.by(() => {
		return [inputs.composeContent.value, inputs.overrideContent.value, ...Object.values(includeFilesState)].filter(
			(value) => value.length > 0
		);
	});
	const codeEditorContext = {
		get envContent() {
			return inputs.envContent.value;
		},
		get composeContents() {
			return allComposeContents;
		},
		get globalVariables() {
			return globalVariableMap;
		}
	};

	async function refreshProjectDetails(options: RefreshProjectDetailsOptions = {}) {
		if (!projectId) return;
		await handleApiResultWithCallbacks({
			result: await tryCatch(projectService.getProjectForEnvironment(envId, projectId)),
			message: m.common_refresh_failed({ resource: m.project() }),
			onSuccess: async (updatedProject) => {
				if (options.forceRebaseDraft || !hasChanges) {
					rebaseEditorDraft(updatedProject, options);
				}
				await syncProjectQueries(updatedProject);
			}
		});
	}

	let restoringFiles = false;
	let restoreActivityId: string | undefined;
	const restoreActivity = useBackupActivity(
		() => envId,
		(activity) => activity.metadata?.['action'] === 'restore_project_backup' && activity.resourceId === projectId,
		handleRestoreActivity,
		() => `project-restore:${projectId}`
	);
	const restoreRunning = $derived(restoreActivity.activeIds.length > 0);

	function handleRestoreActivity(activeIds: string[]) {
		if (restoreActivityId && activeIds.length === 0) {
			void finishRestore(restoreActivityId, restoringFiles);
			restoringFiles = false;
		}
		restoreActivityId = activeIds[0];
		return Promise.all([
			queryClient.invalidateQueries({ queryKey: queryKeys.projects.backupListPrefix(envId, projectId) }),
			queryClient.invalidateQueries({ queryKey: queryKeys.projects.backupPolicies(envId, projectId) })
		]);
	}

	async function finishRestore(activityId: string, files: boolean) {
		const result = hasPermission('activities:read', envId)
			? await tryCatch(activityService.getActivity(activityId, envId, 1))
			: undefined;
		if (!files || result?.data?.activity.status !== 'success') {
			await refreshProjectDetails();
			return;
		}
		await refreshProjectDetails({ forceRebaseDraft: true, preserveEditableDrafts: true, clearLoadedFileCache: true });
		await queryClient.invalidateQueries({
			queryKey: queryKeys.projects.workspace(envId, projectId)
		});
	}

	async function handleSyncFromGit() {
		if (!envId || !project?.gitOpsManagedBy) return;
		isLoading.syncing = true;
		await handleApiResultWithCallbacks({
			result: await tryCatch(gitOpsSyncService.performSync(envId, project.gitOpsManagedBy)),
			message: m.git_sync_failed(),
			setLoadingState: (value) => (isLoading.syncing = value),
			onSuccess: async () => {
				await refreshProjectDetails({
					forceRebaseDraft: true,
					preserveEditableDrafts: true,
					clearLoadedFileCache: true
				});
				await queryClient.invalidateQueries({
					queryKey: queryKeys.gitOpsSyncs.all
				});
				toast.success(m.git_sync_success());
			}
		});
	}

	async function handleCheckProjectUpdates() {
		await checkProjectUpdatesMutation.mutateAsync();
	}

	function formatUrlLabel(raw: string): string {
		const trimmed = raw.trim();
		if (!trimmed) return raw;
		try {
			const parsed = new URL(trimmed);
			return parsed.host || parsed.hostname || trimmed;
		} catch {
			return trimmed;
		}
	}

	const backUrl = $derived.by(() => {
		if (page.url.searchParams.get('from') === 'gitops') {
			return '/gitops';
		}

		return '/projects';
	});

	function composePanelProps() {
		return {
			title: composeFileName,
			language: 'yaml',
			validationMode: 'compose',
			error: inputs.composeContent.error ?? undefined,
			readOnly: !canEditCompose,
			fileId: `project:${projectId}:compose`,
			originalValue: serverComposeContent,
			enableDiff: true,
			editorContext: codeEditorContext,
			gitEditUrl: gitComposeEditUrl
		} as const;
	}

	function overridePanelProps() {
		return {
			title: overrideFileName,
			language: 'yaml',
			validationMode: 'compose',
			error: inputs.overrideContent.error ?? undefined,
			readOnly: !canEditOverride,
			fileId: `project:${projectId}:override`,
			originalValue: serverOverrideContent,
			enableDiff: true,
			editorContext: codeEditorContext,
			gitEditUrl: gitOverrideEditUrl
		} as const;
	}

	function envPanelProps() {
		return {
			title: '.env',
			language: 'env',
			validationMode: 'env',
			error: inputs.envContent.error ?? undefined,
			readOnly: !canEditEnv,
			fileId: `project:${projectId}:env`,
			originalValue: serverEnvContent,
			enableDiff: true,
			editorContext: codeEditorContext
		} as const;
	}

	const projectExtraActions = $derived.by((): ActionButton[] => {
		const list: ActionButton[] = [];
		if (!isDiscovered && canArchiveProject) {
			list.push({
				id: 'archive',
				action: 'archive',
				label: project?.isArchived ? m.projects_unarchive() : m.projects_archive(),
				group: 'manage',
				placement: project?.isArchived ? 'primary' : undefined,
				loading: isLoading.archiving,
				disabled: archiveRequiresStopped,
				disabledReason: archiveRequiresStopped ? m.projects_archive_requires_stopped() : undefined,
				onclick: handleArchiveToggle
			});
		}
		if (!isDiscovered && projectTransferTargets(envId).length > 0) {
			list.push({
				id: 'copy-or-move',
				action: 'base',
				label: m.copy_or_move(),
				icon: FolderMoveIcon,
				group: 'manage',
				onclick: () => (transferOpen = true)
			});
		}
		if (!isDiscovered && hasPermission('projects:export', envId)) {
			list.push({
				id: 'export',
				action: 'base',
				label: m.images_export(),
				icon: DownloadIcon,
				group: 'manage',
				onclick: () => (exportOpen = true)
			});
		}
		list.push(
			pinDashboardAction('pin-dashboard', m.pin_to_dashboard(), () =>
				createDashboardWidget('resource', {
					resourceKind: 'projects',
					environmentIds: [envId],
					resourceId: projectId
				})
			)
		);
		return list;
	});
</script>

{#snippet historyAction()}
	{#if project?.composeHistoryLimit !== undefined}
		<ArcaneButton
			action="base"
			tone="ghost"
			size="icon"
			class={layoutMode === 'tree' ? 'size-6' : undefined}
			showLabel={false}
			icon={ClockIcon}
			customLabel={m.history()}
			onclick={() => (historyOpen = true)}
		/>
	{/if}
{/snippet}

{#snippet projectComposeTab(project: Project)}
	<Tabs.Content value="compose" class="h-full min-h-0">
		<div class="flex h-full min-h-0 flex-col">
			{@render configurationErrorNotice()}
			{@render gitSourceNotice()}
			{@render composeFilesNotice()}
			{#if removeOverride}
				<p class="mb-2 text-sm text-warning">{m.override_removal_pending({ filename: overrideFileName })}</p>
			{/if}
			{#if restoredRevision && validateOverride && !overrideValidationReady && !overrideVisible}
				<!-- The inactive override must also pass editor validation before Save. -->
				<div hidden>
					<CodePanel
						{...overridePanelProps()}
						variant="plain"
						value={inputs.overrideContent.value}
						bind:hasErrors={overrideHasErrors}
						bind:validationReady={overrideValidationReady}
					/>
				</div>
			{/if}
			{#if lastPrefsProjectId === project.id}
				<div class="mb-3 flex shrink-0 flex-wrap items-center justify-between gap-2">
					<div class="flex items-center gap-2">
						<label
							for="layout-mode-toggle"
							class="cursor-pointer text-xs text-muted-foreground"
							title={m.project_view_description()}
						>
							{m.workspace()}
						</label>
						<Switch
							id="layout-mode-toggle"
							checked={layoutMode === 'tree'}
							aria-label={m.project_view_description()}
							onCheckedChange={(checked) => {
								layoutMode = checked ? 'tree' : 'classic';
								if (checked) {
									openFileTab('compose');
									selectedIncludeTabPreference = null;
								}
								persistPrefs();
							}}
						/>
					</div>

					{#if canUpdateProject}
						<div
							class={cn(
								// Negative margins cancel the border + padding so toggling the highlight never shifts layout.
								'-my-1.25 -mr-1.25 flex items-center gap-2 rounded-xl border py-1 pr-1 pl-3 transition-colors duration-200',
								hasChanges ? 'border-warning/30 bg-warning/10' : 'border-transparent'
							)}
						>
							<span class={cn('text-xs', hasChanges ? 'font-medium text-warning' : 'text-success')}>
								{hasChanges ? m.common_unsaved_changes() : m.common_all_changes_saved()}
							</span>
							{#if hasChanges}
								<ArcaneButton
									action="base"
									tone="outline"
									icon={ResetIcon}
									customLabel={m.common_reset()}
									disabled={isLoading.saving}
									onclick={() => rebaseEditorDraft(project)}
								/>
							{/if}
							<ArcaneButton
								action="save"
								tone={hasChanges ? 'outline-warning' : undefined}
								class="min-w-20"
								disabled={!canSave}
								loading={isLoading.saving}
								loadingLabel={m.common_saving()}
								{@attach clickOnShortcut(['mod', 's'])}
								onclick={handleSaveChanges}
							/>
						</div>
					{/if}
				</div>

				{#if layoutMode === 'tree' && projectWorkspaceFolders.truncated}
					<Alert.Root class="mb-3 shrink-0">
						<AlertIcon class="size-4" />
						<Alert.Description>{m.volumes_workspace_truncated()}</Alert.Description>
					</Alert.Root>
				{/if}

				<div class="flex min-h-0 flex-1 flex-col">
					{#if layoutMode === 'tree'}
						<div class="flex h-full min-h-0 flex-1 flex-col">
							<ResizableSplit
								{...composeTreeSplitProps}
								class="h-full min-h-80 flex-1 data-stacked:h-auto"
								firstClass="flex min-h-0 flex-col data-stacked:max-h-44 data-stacked:flex-none"
								secondClass="flex min-h-0 flex-col data-stacked:min-h-72"
								bind:size={treePaneWidth}
								ariaLabel={m.compose_editor_resize_files_panel()}
								persistKey="arcane.compose.split:tree"
								persistStorage="local"
								onResizeEnd={persistPrefs}
							>
								{#snippet first()}
									<WorkspaceFileTreePanel
										leadingRows={projectWorkspaceLeadingRows}
										rootMenuItems={projectWorkspaceRootMenuItems}
										entries={projectWorkspaceEntries}
										loadedFolders={projectWorkspaceFolders.loaded}
										onOpenFolder={projectWorkspaceFolders.load}
										{selectedFile}
										disabled={!canEditProjectWorkspace}
										readOnlyMessage={gitOwnsFiles ? m.projects_workspace_readonly_git() : undefined}
										onSelect={selectProjectWorkspaceFile}
										onCreateFile={createProjectWorkspaceFile}
										onCreateFolder={createProjectWorkspaceFolder}
										onUpload={uploadProjectWorkspaceFiles}
										onDownload={downloadProjectWorkspaceFile}
										validateName={(name, parentPath, mode) =>
											validateProjectWorkspaceFileName(
												name,
												parentPath,
												composeFileName,
												mode === 'create_file' ? creatableManagedRootNames : undefined
											)
										}
										onRename={renameProjectWorkspaceFile}
										onMove={moveProjectWorkspaceFile}
										onDelete={deleteProjectWorkspaceFile}
									/>
								{/snippet}

								{#snippet second()}
									<EditorTabStrip
										tabs={treeTabs}
										activeKey={activeTreeTab}
										onSelect={openFileTab}
										onClose={closeFileTab}
									>
										{#snippet actions()}
											{#if activeTreeTab === 'compose' || activeTreeTab === 'override'}
												{@render historyAction()}
											{/if}
											<ComposeFileEditorPanel
												bind:outlineOpen={treeOutlineOpen}
												bind:diffOpen={treeDiffOpen}
												bind:commandPaletteOpen={treeCommandPaletteOpen}
											/>
										{/snippet}
										{@render activeWorkspaceEditor()}
									</EditorTabStrip>
								{/snippet}
							</ResizableSplit>
						</div>
					{:else}
						<div class="flex h-full min-h-0 flex-col gap-4">
							{@render includeFileNavigation(project)}

							{#if selectedIncludeTab}
								{@render selectedIncludeEditor(project, selectedIncludeTab)}
							{:else}
								<ResizableSplit
									class="min-h-80 flex-1 data-stacked:h-auto lg:gap-2"
									firstClass="flex min-h-0 flex-col data-stacked:min-h-72"
									secondClass={
										envActive || configurationError
											? 'flex min-h-0 flex-col data-stacked:min-h-56'
											: 'flex min-h-0 flex-col data-stacked:flex-none'
									}
									bind:size={composeSplitWidth}
									minSize={minComposePaneWidth}
									minSecondSize={minEnvPaneWidth}
									defaultRatio={0.6}
									stackBelow="auto"
									ariaLabel={m.compose_editor_resize_compose_env()}
									persistKey={`arcane.compose.split:${project.id}:classic`}
									onResizeEnd={persistPrefs}
								>
									{#snippet first()}
										{@render composeOverrideEditor()}
									{/snippet}

									{#snippet second()}
										<div class="flex min-h-0 flex-1 flex-col">
											{#if configurationError}
												{@render envUnavailable()}
											{:else if envActive}
												<CodePanel
													{...envPanelProps()}
													bind:open={envOpen}
													bind:value={inputs.envContent.value}
													bind:hasErrors={envHasErrors}
													bind:validationReady={envValidationReady}
												/>
											{:else if canEditEnv}
												<button
													type="button"
													class="flex shrink-0 items-center gap-2 rounded-lg border border-dashed border-border px-3 py-2 text-sm font-medium text-muted-foreground transition-colors hover:bg-card hover:text-foreground"
													onclick={handleAddEnv}
												>
													<CreateFileIcon class="size-4 shrink-0" />
													<span>{m.add_env_file()}</span>
												</button>
											{/if}
										</div>
									{/snippet}
								</ResizableSplit>
							{/if}
						</div>
					{/if}
				</div>
			{/if}
		</div>
	</Tabs.Content>
{/snippet}

{#snippet workspaceFileEditor(relativePath: string)}
	{#if projectWorkspaceLoadErrors[relativePath]}
		<div class="flex h-full min-h-0 items-center justify-center px-4 text-sm text-destructive">
			{projectWorkspaceLoadErrors[relativePath]}
		</div>
	{:else if
		selectedProjectWorkspaceMetadata?.editable === false && selectedProjectWorkspaceMetadata.content === undefined
	}
		<div class="flex h-full min-h-0 items-center justify-center px-4 text-center text-sm text-muted-foreground">
			{workspaceReadOnlyMessage(selectedProjectWorkspaceMetadata.readOnlyReason, projectWorkspaceMaxFileSizeMb)}
		</div>
	{:else if selectedProjectWorkspaceMetadata?.editable === false}
		<CodePanel
			variant="plain"
			open={true}
			title={relativePath}
			language={workspaceFileLanguage(relativePath)}
			validationMode="none"
			value={selectedProjectWorkspaceMetadata.content ?? ''}
			readOnly={true}
			editorContext={codeEditorContext}
			gitEditUrl={gitOpsFileEditUrl(lifecycleSync, relativePath)}
		/>
	{:else if projectWorkspaceContents[relativePath] === undefined}
		<div class="flex h-full min-h-0 items-center justify-center text-muted-foreground">
			{m.common_loading()}
		</div>
	{:else}
		<CodePanel
			variant="plain"
			open={true}
			title={relativePath}
			language={workspaceFileLanguage(relativePath)}
			validationMode="none"
			bind:value={projectWorkspaceContents[relativePath]}
			readOnly={!canEditProjectWorkspace}
			bind:hasErrors={projectWorkspaceHasErrors[relativePath]}
			bind:validationReady={projectWorkspaceValidationReady[relativePath]}
			fileId={`project:${projectId}:file:${relativePath}`}
			originalValue={loadedProjectWorkspaceContents[relativePath] ?? ''}
			enableDiff={true}
			editorContext={codeEditorContext}
			bind:outlineOpen={treeOutlineOpen}
			bind:diffOpen={treeDiffOpen}
			bind:commandPaletteOpen={treeCommandPaletteOpen}
		/>
	{/if}
{/snippet}

{#snippet projectStatus(project: Project)}
	{#if project.status}
		{const showTooltip = $derived(project.status.toLowerCase() === 'unknown' && project.statusReason)}
		{#if showTooltip}
			<ArcaneTooltip.Root>
				<ArcaneTooltip.Trigger>
					<Badge variant={getStatusVariant(project.status)} minWidth="20">
						{capitalizeFirstLetter(project.status)}
					</Badge>
				</ArcaneTooltip.Trigger>
				<ArcaneTooltip.Content>
					<p class="max-w-xs text-xs">{project.statusReason}</p>
				</ArcaneTooltip.Content>
			</ArcaneTooltip.Root>
		{:else}
			<Badge variant={getStatusVariant(project.status)} minWidth="20">
				{capitalizeFirstLetter(project.status)}
			</Badge>
		{/if}
	{/if}
{/snippet}

{#snippet overrideEditorToolbar(overrideExpanded: boolean)}
	<div class={['flex shrink-0 items-center gap-1 px-2 py-1', overrideExpanded && 'border-b border-border']}>
		<button
			type="button"
			class="flex min-w-0 flex-1 items-center gap-2 py-1 text-sm font-medium hover:text-foreground"
			aria-expanded={overrideOpen}
			onclick={() => (overrideOpen = !overrideOpen)}
		>
			{#if overrideOpen}
				<ArrowDownIcon class="size-4 shrink-0 text-muted-foreground" />
			{:else}
				<ArrowRightIcon class="size-4 shrink-0 text-muted-foreground" />
			{/if}
			<FileTextIcon class="size-4 shrink-0 text-muted-foreground" />
			<span class="truncate">{overrideFileName}</span>
			{#if overrideHasChanges}
				<span
					class="size-1.5 shrink-0 rounded-full bg-primary"
					role="img"
					aria-label={m.common_unsaved_changes()}
				></span>
			{/if}
			{#if !overrideOpen}
				<span class="hidden truncate text-xs font-normal text-muted-foreground sm:inline">
					{m.compose_override_hint()}
				</span>
			{/if}
		</button>
		{#if overrideExpanded}
			{@render historyAction()}
			<ArcaneButton
				action="base"
				tone={overrideOutlineOpen ? 'outline-primary' : 'ghost'}
				size="icon"
				showLabel={false}
				icon={FileTextIcon}
				customLabel={m.compose_editor_toggle_outline()}
				aria-pressed={overrideOutlineOpen}
				onclick={() => (overrideOutlineOpen = !overrideOutlineOpen)}
			/>
			<ArcaneButton
				action="base"
				tone={overrideDiffOpen ? 'outline-primary' : 'ghost'}
				size="icon"
				showLabel={false}
				icon={ArrowsUpDownIcon}
				customLabel={m.compose_editor_toggle_diff()}
				aria-pressed={overrideDiffOpen}
				onclick={() => (overrideDiffOpen = !overrideDiffOpen)}
			/>
			<ArcaneButton
				action="base"
				tone="ghost"
				size="icon"
				showLabel={false}
				icon={SearchIcon}
				customLabel={m.compose_editor_command_palette()}
				onclick={() => (overrideCommandPaletteOpen = true)}
			/>
		{/if}
		{#if canEditOverride}
			<ArcaneButton
				action="base"
				tone="ghost"
				size="icon"
				class="shrink-0 text-muted-foreground! hover:text-destructive!"
				icon={TrashIcon}
				customLabel={m.compose_override_remove()}
				onclick={handleRemoveOverride}
			/>
		{/if}
	</div>
{/snippet}

{#snippet projectGitBackupTab(project: Project)}
	<Tabs.Content value="backup" class="h-full min-h-0 overflow-y-auto">
		{#if selectedTab === 'backup' || openedTabs.has('backup')}
			<ProjectGitBackupSummary
				environmentId={envId}
				projectId={project.id}
				projectName={project.name}
				hasUnsavedChanges={hasChanges}
				onSynced={() =>
					refreshProjectDetails({
						forceRebaseDraft: true,
						preserveEditableDrafts: true,
						clearLoadedFileCache: true
					})
				}
				onDisconnected={() => refreshProjectDetails()}
			/>
		{/if}
	</Tabs.Content>
{/snippet}

{#snippet projectServiceAndJobPanels(project: Project)}
	<div class="flex h-full min-h-0 flex-col">
		<div class="flex min-h-0 flex-1 flex-col">
			<ProjectServicesPanel
				services={project.runtimeServices}
				{projectId}
				environmentId={envId}
				updateInfoByRef={project.updateInfo?.updateInfoByRef}
				onRefresh={() => refreshProjectDetails()}
			/>
		</div>
		{#if project.jobs?.length}
			<div class="flex max-h-1/2 min-h-0 shrink-0 flex-col">
				<ProjectJobsPanel jobs={project.jobs} {projectId} environmentId={envId} />
			</div>
		{/if}
	</div>
{/snippet}

{#snippet projectServicesTab(project: Project)}
	<Tabs.Content value="services" class="h-full min-h-0">
		{#if selectedTab === 'services' || openedTabs.has('services')}
			<div class="flex h-full min-h-0 flex-col">
				{#if isDiscovered}
					<Alert.Root variant="default" class="mb-4 shrink-0">
						<AlertIcon class="size-4" />
						<Alert.Title>{m.projects_external_notice_title()}</Alert.Title>
						<Alert.Description>
							{m.projects_external_notice_description()}
							{#if project.path}
								<div class="mt-1 font-mono text-xs text-muted-foreground">{project.path}</div>
							{/if}
						</Alert.Description>
					</Alert.Root>
				{/if}
				{@render configurationErrorNotice()}
				{#if canViewProjectLogs}
					<div class="flex min-h-0 flex-1 flex-col">
						<ResizableSplit
							class="h-full min-h-0 flex-1"
							variant="gap"
							handleSize={12}
							firstClass="flex min-h-0 flex-col"
							secondClass="flex min-h-0 flex-col"
							minSize={200}
							maxSize={480}
							minSecondSize={360}
							defaultRatio={0.22}
							stackBelow={1024}
							ariaLabel={m.common_logs()}
							persistKey="arcane.project.services-split"
							persistStorage="local"
						>
							{#snippet first()}
								{@render projectServiceAndJobPanels(project)}
							{/snippet}
							{#snippet second()}
								<div class="flex h-full min-h-0 flex-col overflow-hidden">
									<ProjectsLogsPanel
										projectId={project.id}
										environmentId={envId}
										bind:autoScroll={autoScrollProjectLogs}
									/>
								</div>
							{/snippet}
						</ResizableSplit>
					</div>
				{:else}
					<div class="flex min-h-0 flex-1 flex-col">
						{@render projectServiceAndJobPanels(project)}
					</div>
				{/if}
			</div>
		{/if}
	</Tabs.Content>
{/snippet}

{#snippet selectedIncludeEditor(project: Project, selectedIncludeTab: string)}
	{const includeFile = $derived(project?.includeFiles?.find((f) => f.relativePath === selectedIncludeTab))}
	{const workspaceEntry = $derived(projectWorkspaceEntries.find((f) => f.relativePath === selectedIncludeTab))}
	{const dirFile = $derived(!includeFile ? workspaceEntry : undefined)}
	{const sourceLocked = $derived(workspaceEntry?.editable === false)}
	{#if projectWorkspaceLoadErrors[selectedIncludeTab]}
		<div class="flex h-full min-h-0 items-center justify-center rounded-lg border px-4 text-sm text-destructive">
			{projectWorkspaceLoadErrors[selectedIncludeTab]}
		</div>
	{:else if includeFile && includeFilesState[includeFile.relativePath] !== undefined}
		<CodePanel
			bind:open={includeFilesPanelStates[includeFile.relativePath]}
			title={includeFile.relativePath}
			language="yaml"
			validationMode="compose"
			bind:value={includeFilesState[includeFile.relativePath]}
			readOnly={sourceLocked}
			bind:hasErrors={includeFilesHasErrors[includeFile.relativePath]}
			bind:validationReady={includeFilesValidationReady[includeFile.relativePath]}
			fileId={`project:${projectId}:include:${includeFile.relativePath}`}
			originalValue={serverIncludeFiles[includeFile.relativePath] ?? ''}
			enableDiff={true}
			editorContext={codeEditorContext}
			gitEditUrl={gitOpsFileEditUrl(lifecycleSync, includeFile.relativePath)}
		/>
	{:else if dirFile && loadedDirectoryFileContents[dirFile.relativePath] !== undefined}
		<CodePanel
			open={true}
			title={dirFile.relativePath}
			language="env"
			value={loadedDirectoryFileContents[dirFile.relativePath]}
			readOnly={true}
		/>
	{:else}
		<div class="flex h-full min-h-0 items-center justify-center rounded-lg border text-muted-foreground">
			{m.common_loading()}
		</div>
	{/if}
{/snippet}

{#snippet gitLifecycleHookSummary()}
	{#if hasLifecycleHook && lifecycleSync?.preDeployScriptPath}
		<div class="flex items-center gap-1.5 font-mono text-xs">
			<span class="text-muted-foreground">{m.git_sync_pre_deploy_title()}:</span>
			<span class="rounded-xl bg-muted px-1.5 py-0.5">{lifecycleSync.preDeployScriptPath}</span>
			<span class="text-muted-foreground">
				{m.lifecycle_inline_runner_summary({
					image: lifecycleSync.preDeployRunnerImage || 'alpine:latest',
					network: lifecycleSync.preDeployNetworkMode || 'none'
				})}
			</span>
		</div>
	{/if}
{/snippet}

{#snippet gitRepositoryLink()}
	{#if gitProjectUrl}
		<ArcaneButton
			action="base"
			tone="outline"
			href={gitProjectUrl}
			target="_blank"
			rel="noopener noreferrer"
			icon={ExternalLinkIcon}
			customLabel={m.git_open_project_in_repository()}
		/>
	{/if}
{/snippet}

{#snippet gitSourceNotice()}
	{#if gitSyncsBothWays}
		<Alert.Root variant="default" class="mb-4">
			<GitBranchIcon class="size-4" />
			<div class="flex flex-col items-start justify-between gap-4 sm:flex-row sm:items-center">
				<div class="flex-1">
					<Alert.Title>{m.git_sync()} · {m.pull_and_push()}</Alert.Title>
					<Alert.Description>
						{m.git_two_way_notice()}
						<div class="mt-2 flex flex-col gap-1">
							{@render gitLifecycleHookSummary()}
						</div>
					</Alert.Description>
				</div>
				<div class="flex shrink-0 flex-wrap items-center gap-2">
					{@render gitRepositoryLink()}
				</div>
			</div>
		</Alert.Root>
	{:else if gitOwnsFiles}
		<Alert.Root variant="default" class="mb-4">
			<AlertIcon class="size-4" />
			<div class="flex flex-col items-start justify-between gap-4 sm:flex-row sm:items-center">
				<div class="flex-1">
					<Alert.Title>{m.git()} {m.read_only_label()}</Alert.Title>
					<Alert.Description>
						{m.git_managed_readonly_alert()}
						<br />
						<div class="mt-2 flex flex-col gap-1">
							{@render gitLifecycleHookSummary()}
							<span class="text-xs text-muted-foreground">
								{m.git_managed_env_note()}
							</span>
						</div>
					</Alert.Description>
				</div>
				<div class="flex shrink-0 flex-wrap items-center gap-2">
					{@render gitRepositoryLink()}
					{#if canSyncFromGit}
						<ArcaneButton
							action="base"
							tone="outline-primary"
							loading={isLoading.syncing}
							onclick={handleSyncFromGit}
							icon={RefreshIcon}
							customLabel={m.git_sync_from_git()}
							loadingLabel={m.common_syncing()}
						/>
					{/if}
				</div>
			</div>
		</Alert.Root>
	{/if}
{/snippet}

{#snippet configurationErrorNotice()}
	{#if configurationErrorMessage}
		<Alert.Root variant="destructive" class="mb-4">
			<AlertIcon class="size-4" />
			<Alert.Title>{m.env_file_unreadable_title()}</Alert.Title>
			<Alert.Description>{configurationErrorMessage}</Alert.Description>
		</Alert.Root>
	{/if}
{/snippet}

{#snippet composeFilesNotice()}
	{#if composeFiles.length > 1}
		<Alert.Root variant="default" class="mb-4">
			<AlertIcon class="size-4" />
			<Alert.Title>{m.compose_multiple_files_title()}</Alert.Title>
			<Alert.Description>
				{m.compose_multiple_files_description()}
				<div class="mt-2 flex flex-wrap gap-1.5">
					{#each withOccurrenceKeys(composeFiles) as file (file.key)}
						<span class="rounded-xl bg-muted px-1.5 py-0.5 font-mono text-xs">{file.value}</span>
					{/each}
				</div>
			</Alert.Description>
		</Alert.Root>
	{/if}
{/snippet}

{#snippet envUnavailable()}
	<div
		class="flex h-full min-h-0 flex-1 items-center justify-center rounded-lg border border-border px-4 text-center text-sm text-muted-foreground"
	>
		{m.env_file_unavailable()}
	</div>
{/snippet}

{#snippet activeWorkspaceEditor()}
	{#key activeTreeTab}
		{#if activeTreeTab === 'compose'}
			<CodePanel
				variant="plain"
				{...composePanelProps()}
				bind:open={composeOpen}
				bind:value={inputs.composeContent.value}
				bind:hasErrors={composeHasErrors}
				bind:validationReady={composeValidationReady}
				bind:outlineOpen={treeOutlineOpen}
				bind:diffOpen={treeDiffOpen}
				bind:commandPaletteOpen={treeCommandPaletteOpen}
			/>
		{:else if activeTreeTab === 'override'}
			<div class="flex min-h-0 flex-1 flex-col">
				<div class="flex shrink-0 items-center justify-between gap-2 border-b border-border px-3 py-2">
					<p class="text-xs text-muted-foreground">
						{m.compose_override_hint()}
					</p>
					{#if canEditOverride}
						<button
							type="button"
							class="flex shrink-0 items-center gap-1 text-xs font-medium text-muted-foreground hover:text-destructive"
							onclick={handleRemoveOverride}
						>
							<TrashIcon class="size-3.5 shrink-0" />
							<span>{m.compose_override_remove()}</span>
						</button>
					{/if}
				</div>
				<CodePanel
					variant="plain"
					open={true}
					{...overridePanelProps()}
					bind:value={inputs.overrideContent.value}
					bind:hasErrors={overrideHasErrors}
					bind:validationReady={overrideValidationReady}
					bind:outlineOpen={treeOutlineOpen}
					bind:diffOpen={treeDiffOpen}
					bind:commandPaletteOpen={treeCommandPaletteOpen}
				/>
			</div>
		{:else if activeTreeTab === 'env'}
			{#if configurationError}
				{@render envUnavailable()}
			{:else}
				<CodePanel
					variant="plain"
					{...envPanelProps()}
					bind:open={envOpen}
					bind:value={inputs.envContent.value}
					bind:hasErrors={envHasErrors}
					bind:validationReady={envValidationReady}
					bind:outlineOpen={treeOutlineOpen}
					bind:diffOpen={treeDiffOpen}
					bind:commandPaletteOpen={treeCommandPaletteOpen}
				/>
			{/if}
		{:else if activeTreeTab.startsWith('file:')}
			{const relativePath = $derived(activeTreeTab.slice(5))}
			{@render workspaceFileEditor(relativePath)}
		{/if}
	{/key}
{/snippet}

{#snippet includeFileNavigation(project: Project)}
	{#if project.includeFiles?.length || lifecycleFilePath}
		<div class="rounded-lg border border-border bg-card">
			<div class="scrollbar-hide flex gap-2 overflow-x-auto border-b border-border p-2">
				{#each project?.includeFiles ?? [] as includeFile (includeFile.relativePath)}
					<ArcaneButton
						action="base"
						tone={selectedIncludeTab === includeFile.relativePath ? 'outline-primary' : 'ghost'}
						class="shrink-0"
						onclick={() => toggleIncludeFileTab(includeFile.relativePath)}
						icon={FileTextIcon}
						customLabel={includeFile.relativePath}
					/>
				{/each}
				{#if lifecycleFilePath}
					{const scriptPath = $derived(lifecycleFilePath)}
					<ArcaneButton
						action="base"
						tone={selectedIncludeTab === scriptPath ? 'outline-primary' : 'ghost'}
						class="shrink-0"
						onclick={() => toggleIncludeFileTab(scriptPath)}
						icon={CodeIcon}
						customLabel={scriptPath}
					/>
				{/if}
			</div>
		</div>
	{/if}
{/snippet}

{#snippet composeOverrideEditor()}
	{const overrideExpanded = $derived(overrideActive && overrideOpen)}
	<div class="flex min-h-0 flex-1 flex-col gap-2">
		{#if overrideExpanded}
			<button
				type="button"
				class="flex shrink-0 items-center gap-2 rounded-lg border border-border bg-card px-2 py-2 text-sm font-medium hover:text-foreground"
				aria-expanded="false"
				onclick={() => (overrideOpen = false)}
			>
				<ArrowRightIcon class="size-4 shrink-0 text-muted-foreground" />
				<CodeIcon class="size-4 shrink-0 text-muted-foreground" />
				<span class="truncate">{composeFileName}</span>
				{#if composeHasChanges}
					<span
						class="size-1.5 shrink-0 rounded-full bg-primary"
						role="img"
						aria-label={m.common_unsaved_changes()}
					></span>
				{/if}
			</button>
		{:else}
			<div class="flex min-h-0 flex-1 flex-col">
				<CodePanel
					{...composePanelProps()}
					toolbarActions={historyAction}
					bind:diffOpen={composeDiffOpen}
					bind:open={composeOpen}
					bind:value={inputs.composeContent.value}
					bind:hasErrors={composeHasErrors}
					bind:validationReady={composeValidationReady}
				/>
			</div>
		{/if}
		{#if overrideActive}
			<div
				class={[
					'flex min-h-0 flex-col overflow-hidden rounded-lg border border-border bg-card',
					overrideExpanded ? 'flex-1' : 'shrink-0'
				]}
			>
				{@render overrideEditorToolbar(overrideExpanded)}
				{#if overrideExpanded}
					<div class="flex min-h-0 flex-1 flex-col">
						<CodePanel
							{...overridePanelProps()}
							variant="plain"
							bind:value={inputs.overrideContent.value}
							bind:hasErrors={overrideHasErrors}
							bind:validationReady={overrideValidationReady}
							bind:outlineOpen={overrideOutlineOpen}
							bind:diffOpen={overrideDiffOpen}
							bind:commandPaletteOpen={overrideCommandPaletteOpen}
						/>
					</div>
				{/if}
			</div>
		{:else if canEditOverride}
			<button
				type="button"
				class="flex shrink-0 items-center gap-2 rounded-lg border border-dashed border-border px-3 py-2 text-sm font-medium text-muted-foreground transition-colors hover:bg-card hover:text-foreground"
				onclick={handleAddOverride}
			>
				<CreateFileIcon class="size-4 shrink-0" />
				<span>{m.compose_override_add()}</span>
			</button>
		{/if}
	</div>
{/snippet}

{#snippet projectHeader(project: Project)}
	<div class="flex min-w-0 items-start gap-2.5">
		<IconImage
			src={getThemedIconUrl(project, mode.current)}
			alt={project.name}
			fallback={ProjectsIcon}
			class="size-6"
			containerClass="size-9 bg-transparent ring-0"
		/>
		<div class="min-w-0 flex-1">
			<div class="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1">
				<div class="flex min-h-9 min-w-0 items-center @max-xl:flex-wrap">
					<EnvironmentDestinationSelect value={envId} variant="prefix" readonly />
					{#if !isDiscovered}
						<ProjectDirectorySelect value={project.projectsRoot} environmentId={envId} readonly />
					{/if}
					<EditableName
						bind:value={inputs.name.value}
						displayValue={effectiveName}
						bind:ref={nameInputRef}
						variant="inline"
						error={inputs.name.error ?? undefined}
						originalValue={serverName}
						canEdit={canEditName}
						disabledMessage={nameDisabledMessage}
						onCommit={saveNameIfChanged}
						class="min-w-0 sm:max-w-56 md:max-w-72 lg:max-w-88"
					/>
				</div>
				{@render projectStatus(project)}
				{#if isDiscovered}
					<Badge variant="gray" minWidth="20" title={m.projects_external_tooltip()}>
						{m.projects_external_badge()}
					</Badge>
				{/if}
				{#if project.isArchived}
					<Badge variant="gray" minWidth="20">{m.projects_archived_badge()}</Badge>
				{/if}
				{#if !isDiscovered || project.tags?.length}
					<ProjectTagEditor
						tags={project.tags ?? []}
						availableTags={availableProjectTags}
						canEdit={canUpdateProject && !isDiscovered}
						onToggle={handleProjectTagToggle}
					/>
				{/if}
				<ProjectUpdateItem
					updateInfo={project.updateInfo}
					environmentId={envId}
					onCheck={handleCheckProjectUpdates}
					checking={checkProjectUpdatesMutation.isPending}
					disabled={!!project.isArchived || isDiscovered || composeActionsBlocked}
				/>
			</div>

			{#if project.urls && project.urls.length > 0}
				<div class="mt-1 flex min-w-0 flex-wrap items-center gap-1.5">
					{#each project.urls as { url, label } (url)}
						<a
							class="inline-flex h-6 max-w-40 min-w-0 items-center gap-1.5 rounded-lg border border-info/20 bg-background/70 px-2.5 text-xs font-semibold ring-offset-background transition-colors hover:border-info/40 hover:bg-info/10 focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2 focus-visible:outline-none sm:max-w-56 md:max-w-72 dark:bg-info/20 dark:hover:bg-info/30"
							href={toSafeHref(url)}
							target="_blank"
							rel="external noopener noreferrer"
							title={url}
						>
							<GlobeIcon class="size-3 text-info" />
							<span class="truncate">{label || formatUrlLabel(url)}</span>
						</a>
					{/each}
				</div>
			{/if}

			{#if project.lastSyncCommit}
				{const commitUrl = $derived(
					project.gitRepositoryURL
						? toGitRouteUrl(
								project.gitRepositoryURL,
								'commit',
								project.lastSyncCommit,
								'',
								project.gitRepositoryProvider
							)
						: null
				)}
				<div class="mt-1 flex flex-wrap items-center gap-4 text-xs text-muted-foreground">
					<div class="flex items-center gap-1.5">
						<span class="hidden sm:inline">{m.commit()}:</span>
						{#if commitUrl}
							<a
								href={commitUrl}
								target="_blank"
								rel="external"
								class="font-mono transition-colors hover:text-primary sm:rounded sm:bg-muted sm:px-1.5 sm:py-0.5"
							>
								{project.lastSyncCommit}
							</a>
						{:else}
							<span class="font-mono sm:rounded sm:bg-muted sm:px-1.5 sm:py-0.5">
								{project.lastSyncCommit}
							</span>
						{/if}
					</div>
				</div>
			{/if}
		</div>
	</div>
{/snippet}

{#if project}
	<TabbedPageLayout {backUrl} backLabel={m.common_back()} {tabItems} {selectedTab} onTabChange={selectProjectTab}>
		{#snippet headerInfo()}
			{@render projectHeader(project)}
		{/snippet}

		{#snippet headerActions()}
			<ActionButtons
				id={project.id}
				environmentId={envId}
				name={project.name}
				type="project"
				itemState={project.status}
				{hasBuildDirective}
				disableRedeploy={!!project.redeployDisabled}
				archived={!!project.isArchived}
				limited={isDiscovered}
				disabled={composeActionsBlocked}
				disabledReason={composeActionsBlocked ? m.env_file_unreadable_title() : undefined}
				bind:startLoading={isLoading.deploying}
				bind:stopLoading={isLoading.stopping}
				bind:restartLoading={isLoading.restarting}
				bind:removeLoading={isLoading.removing}
				bind:redeployLoading={isLoading.redeploying}
				onActionComplete={() => {
					void refreshProjectDetails();
				}}
				onRefresh={async () => {
					await refreshProjectDetails({
						clearLoadedFileCache: true
					});
					if (!isDiscovered) {
						await queryClient.invalidateQueries({
							queryKey: queryKeys.projects.workspace(envId, projectId)
						});
					}
				}}
				extraActions={projectExtraActions}
				hasUnsavedChanges={hasChanges}
				onSaveChanges={handleSaveChanges}
				onBeforeRemoveNavigate={() => leaveGuard.allowLeave()}
			/>
		{/snippet}

		{#snippet tabContent()}
			{#if !isDiscovered}
				{@render projectComposeTab(project)}
			{/if}

			{@render projectServicesTab(project)}

			{#if !isDiscovered}
				<Tabs.Content value="metrics" class="h-full min-h-0 overflow-y-auto">
					{#if selectedTab === 'metrics'}
						<MetricsHistoryPanel environmentId={envId} target={{ kind: 'project', projectId: project.id }} />
					{/if}
				</Tabs.Content>

				{#if !gitOwnsFiles}
					{@render projectGitBackupTab(project)}
				{/if}

				<Tabs.Content value="backups" class="h-full min-h-0 overflow-y-auto">
					{#if selectedTab === 'backups' || openedTabs.has('backups')}
						<ProjectBackupsPanel
							projectId={project.id}
							environmentId={envId}
							running={projectRunning}
							{restoreRunning}
							onRestoreStarted={(activityId, files) => {
								restoringFiles = files;
								restoreActivity.accepted(activityId);
							}}
						/>
					{/if}
				</Tabs.Content>
			{/if}
		{/snippet}
	</TabbedPageLayout>
{/if}

{#if project && historyOpen}
	<ProjectHistorySheet
		bind:open={historyOpen}
		{project}
		environmentId={envId}
		{canRestore}
		onRestore={restoreToEditor}
	/>
{/if}
<ProjectTransferDialog bind:open={transferOpen} {project} environmentId={envId} />
<ProjectExportDialog bind:open={exportOpen} {project} environmentId={envId} />
