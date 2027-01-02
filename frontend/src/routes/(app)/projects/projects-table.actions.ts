import { toast } from 'svelte-sonner';

import { openConfirmDialog } from '#lib/components/confirm-dialog/index.js';
import { m } from '#lib/paraglide/messages.js';
import { gitOpsSyncService } from '#lib/services/gitops-sync-service.js';
import { projectService } from '#lib/services/project-service.js';
import { deployOptionsStore } from '#lib/stores/deploy-options.store.svelte.js';
import type { SearchPaginationSortRequest } from '#lib/types/ui/pagination.js';
import { activityToastOptions, extractActivityId } from '#lib/utils/activity-toast.js';
import { extractApiErrorMessage, handleApiResultWithCallbacks } from '#lib/utils/api.js';
import { bulkConfirmAndRun, bulkConfirmTableAction } from '#lib/utils/bulk-actions.js';
import { rowKey } from '#lib/utils/environments.js';
import type { TableActionConfig, TableBulkActionConfig } from '#lib/utils/table-action-types.js';
import { tryCatch } from '#lib/utils/try-catch.js';

import type { ActionStatus } from './projects-table.helpers';

type BulkLoadingState = {
	up: boolean;
	down: boolean;
	redeploy: boolean;
	archive: boolean;
	destroy: boolean;
};

type ActionDeps = {
	getRequestOptions: () => SearchPaginationSortRequest;
	refreshProjects: (options?: SearchPaginationSortRequest) => Promise<void>;
	setSelectedIds: (next: string[]) => void;
	actionStatus: Record<string, ActionStatus>;
	isBulkLoading: BulkLoadingState;
};

type ProjectActionKind =
	| 'start'
	| 'stop'
	| 'startExternal'
	| 'stopExternal'
	| 'restart'
	| 'redeploy'
	| 'archive'
	| 'unarchive';

type ProjectActionConfig = TableActionConfig<ActionStatus>;
type BulkActionConfig = TableBulkActionConfig<keyof BulkLoadingState>;

type DestroyConfirmResult = {
	checkboxes?: {
		volumes?: boolean;
		files?: boolean;
	};
	volumes?: boolean;
	files?: boolean;
};

type ProjectActions = {
	performProjectAction: (action: ProjectActionKind, id: string, environmentId: string) => Promise<void>;
	handleDestroyProject: (id: string, name: string, environmentId: string) => Promise<void>;
	handleSyncFromGit: (projectId: string, gitOpsSyncId: string, environmentId: string) => Promise<void>;
	handleBulkUp: (ids: string[]) => Promise<void>;
	handleBulkDown: (ids: string[]) => Promise<void>;
	handleBulkRedeploy: (ids: string[]) => Promise<void>;
	handleBulkArchive: (ids: string[]) => Promise<void>;
	handleBulkDestroy: (ids: string[]) => void;
};

const projectActionConfigs: Record<ProjectActionKind, ProjectActionConfig> = {
	start: {
		status: 'starting',
		run: (id, environmentId) =>
			projectService.deployProject(id, 'up', deployOptionsStore.takeRequestOptions(), environmentId),
		success: () => m.compose_start_success(),
		failure: () => m.compose_start_failed()
	},
	stop: {
		status: 'stopping',
		run: (id, environmentId) => projectService.downProject(id, environmentId),
		success: () => m.compose_down_success(),
		failure: () => m.compose_stop_failed()
	},
	startExternal: {
		status: 'starting',
		run: (id, environmentId) => projectService.startProject(id, environmentId),
		success: () => m.compose_start_success(),
		failure: () => m.compose_start_failed()
	},
	stopExternal: {
		status: 'stopping',
		run: (id, environmentId) => projectService.stopProject(id, environmentId),
		success: () => m.compose_stop_success(),
		failure: () => m.compose_stop_failed()
	},
	restart: {
		status: 'restarting',
		run: (id, environmentId) => projectService.restartProject(id, undefined, environmentId),
		success: () => m.compose_restart_success(),
		failure: () => m.compose_restart_failed()
	},
	redeploy: {
		status: 'redeploying',
		run: (id, environmentId) =>
			projectService.deployProject(id, 'redeploy', deployOptionsStore.takeRequestOptions(), environmentId),
		success: () => m.compose_pull_success(),
		failure: () => m.compose_pull_failed()
	},
	archive: {
		status: 'archiving',
		run: (id, environmentId) => projectService.archiveProject(id, environmentId),
		success: () => m.compose_archive_success(),
		failure: () => m.compose_archive_failed()
	},
	unarchive: {
		status: 'unarchiving',
		run: (id, environmentId) => projectService.unarchiveProject(id, environmentId),
		success: () => m.compose_unarchive_success(),
		failure: () => m.compose_unarchive_failed()
	}
};

type RunProjectActionOptions = {
	action: ProjectActionKind;
	projectId: string;
	environmentId: string;
	setStatus: (status: ActionStatus) => void;
	onRefresh: () => Promise<unknown>;
};

export async function runProjectAction({
	action,
	projectId,
	environmentId,
	setStatus,
	onRefresh
}: RunProjectActionOptions): Promise<void> {
	const config = projectActionConfigs[action];
	setStatus(config.status);

	const handled = await tryCatch(
		handleApiResultWithCallbacks({
			result: await tryCatch(config.run(projectId, environmentId)),
			message: config.failure(),
			setLoadingState: (value) => {
				setStatus(value ? config.status : '');
			},
			onSuccess: async (data) => {
				toast.success(config.success(), activityToastOptions(extractActivityId(data)));
				await onRefresh();
			}
		})
	);
	if (handled.error !== null) {
		toast.error(m.common_action_failed(), { description: extractApiErrorMessage(handled.error) });
		setStatus('');
	}
}

export function createProjectActions({
	getRequestOptions,
	refreshProjects,
	setSelectedIds,
	actionStatus,
	isBulkLoading
}: ActionDeps): ProjectActions {
	async function performProjectAction(action: ProjectActionKind, id: string, environmentId: string): Promise<void> {
		const key = rowKey({ id, environmentId, environmentTagged: true });
		await runProjectAction({
			action,
			projectId: id,
			environmentId,
			setStatus: (status) => {
				actionStatus[key] = status;
			},
			onRefresh: () => refreshProjects()
		});
	}

	async function handleDestroyProject(id: string, name: string, environmentId: string): Promise<void> {
		const key = rowKey({ id, environmentId, environmentTagged: true });
		openConfirmDialog({
			title: m.common_destroy_title({ resource: name }),
			message: m.common_confirm_destroy_message({ type: m.project() }),
			checkboxes: [
				{
					id: 'volumes',
					label: m.confirm_remove_volumes_warning(),
					initialState: false
				}
			],
			confirm: {
				label: m.compose_destroy(),
				destructive: true,
				action: async (result: DestroyConfirmResult) => {
					const removeVolumes = !!(result?.checkboxes?.volumes ?? result?.volumes);
					actionStatus[key] = 'destroying';

					await handleApiResultWithCallbacks({
						result: await tryCatch(projectService.destroyProject(id, removeVolumes, environmentId)),
						message: m.compose_destroy_failed(),
						setLoadingState: (value) => {
							actionStatus[key] = value ? 'destroying' : '';
						},
						onSuccess: async (data) => {
							toast.success(m.compose_destroy_success(), activityToastOptions(extractActivityId(data)));
							await refreshProjects();
						}
					});
				}
			}
		});
	}

	async function handleSyncFromGit(projectId: string, gitOpsSyncId: string, environmentId: string): Promise<void> {
		const key = rowKey({ id: projectId, environmentId, environmentTagged: true });
		actionStatus[key] = 'syncing';
		const result = await tryCatch(gitOpsSyncService.performSync(environmentId, gitOpsSyncId));

		await handleApiResultWithCallbacks({
			result,
			message: m.git_sync_failed(),
			setLoadingState: (value) => {
				actionStatus[key] = value ? 'syncing' : '';
			},
			onSuccess: async () => {
				toast.success(m.git_sync_success());
				await refreshProjects();
			}
		});
	}

	async function runBulkAction(ids: string[], config: BulkActionConfig): Promise<void> {
		bulkConfirmTableAction(ids, config, {
			setLoading: (key, loading) => (isBulkLoading[key] = loading),
			onComplete: () => refreshProjects(getRequestOptions()),
			clearSelection: () => setSelectedIds([])
		});
	}

	async function handleBulkUp(ids: string[]): Promise<void> {
		// One snapshot for the whole batch — the consuming read would otherwise
		// apply the recreate-volumes opt-in to only the first project. Taken
		// lazily so cancelling the confirm dialog doesn't spend the opt-in.
		let deployOptions: ReturnType<typeof deployOptionsStore.takeRequestOptions> | undefined;
		const title =
			ids.length === 1
				? m.projects_bulk_up_confirm_title_one()
				: m.projects_bulk_up_confirm_title({ count: ids.length });
		const message =
			ids.length === 1
				? m.projects_bulk_up_confirm_message_one()
				: m.projects_bulk_up_confirm_message({ count: ids.length });
		await runBulkAction(ids, {
			title: () => title,
			message: () => message,
			label: m.common_up(),
			loadingKey: 'up',
			run: (id, environmentId) =>
				projectService.deployProject(
					id,
					'up',
					(deployOptions ??= deployOptionsStore.takeRequestOptions()),
					environmentId
				),
			success: (count) => (count === 1 ? m.compose_start_success() : m.projects_bulk_up_success({ count })),
			partial: (success, total, failed) => m.projects_bulk_up_partial({ success, total, failed }),
			failure: () => m.compose_start_failed()
		});
	}

	async function handleBulkDown(ids: string[]): Promise<void> {
		const title =
			ids.length === 1
				? m.projects_bulk_down_confirm_title_one()
				: m.projects_bulk_down_confirm_title({ count: ids.length });
		const message =
			ids.length === 1
				? m.projects_bulk_down_confirm_message_one()
				: m.projects_bulk_down_confirm_message({ count: ids.length });
		await runBulkAction(ids, {
			title: () => title,
			message: () => message,
			label: m.common_down(),
			loadingKey: 'down',
			run: (id, environmentId) => projectService.downProject(id, environmentId),
			success: (count) => (count === 1 ? m.compose_down_success() : m.projects_bulk_down_success({ count })),
			partial: (success, total, failed) => m.projects_bulk_down_partial({ success, total, failed }),
			failure: () => m.compose_stop_failed()
		});
	}

	async function handleBulkRedeploy(ids: string[]): Promise<void> {
		// One lazy snapshot per batch, matching handleBulkUp.
		let deployOptions: ReturnType<typeof deployOptionsStore.takeRequestOptions> | undefined;
		const title =
			ids.length === 1
				? m.common_redeploy_title({ resource: m.project() })
				: m.projects_bulk_redeploy_confirm_title({ count: ids.length });
		const message =
			ids.length === 1
				? m.projects_bulk_redeploy_confirm_message_one()
				: m.projects_bulk_redeploy_confirm_message({ count: ids.length });
		await runBulkAction(ids, {
			title: () => title,
			message: () => message,
			label: m.compose_pull_redeploy(),
			loadingKey: 'redeploy',
			run: (id, environmentId) =>
				projectService.deployProject(
					id,
					'redeploy',
					(deployOptions ??= deployOptionsStore.takeRequestOptions()),
					environmentId
				),
			success: (count) => (count === 1 ? m.compose_redeploy_success() : m.projects_bulk_redeploy_success({ count })),
			partial: (success, total, failed) => m.projects_bulk_redeploy_partial({ success, total, failed }),
			failure: () => m.compose_pull_failed()
		});
	}

	async function handleBulkArchive(ids: string[]): Promise<void> {
		const title =
			ids.length === 1
				? m.projects_bulk_archive_confirm_title_one()
				: m.projects_bulk_archive_confirm_title({ count: ids.length });
		const message =
			ids.length === 1
				? m.projects_bulk_archive_confirm_message_one()
				: m.projects_bulk_archive_confirm_message({ count: ids.length });
		await runBulkAction(ids, {
			title: () => title,
			message: () => message,
			label: m.projects_archive(),
			loadingKey: 'archive',
			run: (id, environmentId) => projectService.archiveProject(id, environmentId),
			success: (count) => (count === 1 ? m.compose_archive_success() : m.projects_bulk_archive_success({ count })),
			partial: (success, total, failed) => m.projects_bulk_archive_partial({ success, total, failed }),
			failure: () => m.compose_archive_failed()
		});
	}

	function handleBulkDestroy(ids: string[]): void {
		const title =
			ids.length === 1
				? m.common_destroy_title({ resource: m.project() })
				: m.destroy_count_projects({ count: ids.length });
		const message =
			ids.length === 1
				? m.destroy_projects_confirm_message_one()
				: m.destroy_projects_confirm_message({ count: ids.length });
		bulkConfirmAndRun({
			ids,
			title,
			message,
			confirmLabel: m.compose_destroy(),
			destructive: true,
			checkboxes: [{ id: 'volumes', label: m.confirm_remove_volumes_warning(), initialState: false }],
			runInEnvironment: (id, environmentId, checkboxStates) =>
				projectService.destroyProject(id, !!checkboxStates['volumes'], environmentId),
			messages: {
				success: (count) => (count === 1 ? m.compose_destroy_success() : m.destroyed_count_projects({ count })),
				partial: (success, total, failed) => m.destroyed_projects_partial({ success, total, failed }),
				failure: () => m.compose_destroy_failed()
			},
			setLoading: (loading) => {
				isBulkLoading.destroy = loading;
			},
			onComplete: () => refreshProjects(getRequestOptions()),
			clearSelection: () => setSelectedIds([]),
			sequential: true
		});
	}

	return {
		performProjectAction,
		handleDestroyProject,
		handleSyncFromGit,
		handleBulkUp,
		handleBulkDown,
		handleBulkRedeploy,
		handleBulkArchive,
		handleBulkDestroy
	};
}
