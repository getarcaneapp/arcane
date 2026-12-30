import type { Activity, ContainerSummary } from '@getarcaneapp/types';
import { toast } from 'svelte-sonner';

import { openConfirmDialog } from '#lib/components/confirm-dialog/index.js';
import { m } from '#lib/paraglide/messages.js';
import { containerService } from '#lib/services/container-service.js';
import { environmentStore } from '#lib/stores/environment.store.svelte.js';
import { activityToastOptions, extractActivityId } from '#lib/utils/activity-toast.js';
import { extractApiErrorMessage, handleApiResultWithCallbacks } from '#lib/utils/api.js';
import { hasPermission } from '#lib/utils/auth.js';
import { bulkConfirmAndRun, bulkConfirmTableAction } from '#lib/utils/bulk-actions.js';
import {
	bulkContainerUpdateOptions,
	confirmAndRemoveContainer,
	confirmAndUpdateContainer,
	runContainerLifecycleAction
} from '#lib/utils/container-actions.js';
import { rowKey, type EnvironmentRow } from '#lib/utils/environments.js';
import type { TableActionConfig, TableBulkActionConfig } from '#lib/utils/table-action-types.js';
import { tryCatch } from '#lib/utils/try-catch.js';

import { getContainerDisplayName, type ActionStatus } from './container-table.helpers';

type BulkLoadingState = {
	start: boolean;
	stop: boolean;
	restart: boolean;
	remove: boolean;
	update: boolean;
};

type ActionDeps = {
	setSelectedIds: (next: string[]) => void;
	refreshContainers: () => Promise<unknown>;
	actionStatus: Record<string, ActionStatus>;
	isBulkLoading: BulkLoadingState;
	/** Shown-environments scope the table rendered; compared only, never sent to the API. */
	scope: () => string;
	onUpdateAccepted: (activity: Activity) => void;
	canRefreshUpdates: () => boolean;
};

type ContainerRow = EnvironmentRow<ContainerSummary>;

type ContainerActionKind = 'start' | 'stop' | 'restart' | 'pause' | 'unpause' | 'redeploy';

type ContainerActionConfig = TableActionConfig<ActionStatus>;
type BulkActionConfig = TableBulkActionConfig<keyof BulkLoadingState>;

const containerActionConfigs: Record<
	Exclude<ContainerActionKind, 'start' | 'stop' | 'restart' | 'pause' | 'unpause'>,
	ContainerActionConfig
> = {
	redeploy: {
		status: 'redeploying',
		run: (id, environmentId) => containerService.redeployContainer(id, environmentId),
		success: () => m.container_redeploy_success(),
		failure: () => m.container_redeploy_failed()
	}
};

export function createContainerActions({
	setSelectedIds,
	refreshContainers,
	actionStatus,
	isBulkLoading,
	scope,
	onUpdateAccepted,
	canRefreshUpdates
}: ActionDeps) {
	async function performContainerAction(action: ContainerActionKind, id: string, environmentId: string) {
		const key = rowKey({ id, environmentId, environmentTagged: true });
		if (action === 'start' || action === 'stop' || action === 'restart' || action === 'pause' || action === 'unpause') {
			await runContainerLifecycleAction({
				action,
				containerId: id,
				environmentId,
				setStatus: (status) => {
					actionStatus[key] = status;
				},
				onRefresh: refreshContainers
			});
			return;
		}

		const config = containerActionConfigs[action];
		actionStatus[key] = config.status;

		const handled = await tryCatch(
			handleApiResultWithCallbacks({
				result: await tryCatch(config.run(id, environmentId)),
				message: config.failure(),
				setLoadingState: (value) => {
					actionStatus[key] = value ? config.status : '';
				},
				async onSuccess(data) {
					toast.success(config.success(), activityToastOptions(extractActivityId(data)));
					await refreshContainers();
				}
			})
		);
		if (handled.error !== null) {
			console.error('Container action failed:', handled.error);
			toast.error(m.containers_action_error(), { description: extractApiErrorMessage(handled.error) });
			actionStatus[key] = '';
		}
	}

	async function handleRemoveContainer(id: string, name: string, environmentId: string) {
		const key = rowKey({ id, environmentId, environmentTagged: true });
		confirmAndRemoveContainer({
			containerId: id,
			containerName: name,
			environmentId,
			setStatus: (status) => {
				actionStatus[key] = status;
			},
			onRefresh: refreshContainers
		});
	}

	async function handleUpdateContainer(container: ContainerRow) {
		const key = rowKey(container);
		const containerName = getContainerDisplayName(container);

		confirmAndUpdateContainer({
			containerId: container.id,
			containerName,
			environmentId: container.environmentId,
			setLoading: (loading) => {
				actionStatus[key] = loading ? 'updating' : '';
			},
			onRefresh: () => (canRefreshUpdates() ? refreshContainers() : undefined),
			onAccepted: onUpdateAccepted
		});
	}

	async function handleRedeployContainer(container: ContainerRow) {
		const key = rowKey(container);
		openConfirmDialog({
			title: m.common_redeploy_title({ resource: getContainerDisplayName(container) }),
			message: m.container_confirm_redeploy_message(),
			confirm: {
				label: m.common_redeploy(),
				destructive: false,
				action: async () => {
					actionStatus[key] = 'redeploying';
					await handleApiResultWithCallbacks({
						result: await tryCatch(containerService.redeployContainer(container.id, container.environmentId)),
						message: m.container_redeploy_failed(),
						setLoadingState: (value) => {
							actionStatus[key] = value ? 'redeploying' : '';
						},
						async onSuccess(data) {
							toast.success(m.container_redeploy_success(), activityToastOptions(extractActivityId(data)));
							await refreshContainers();
						}
					});
				}
			}
		});
	}

	function runBulkAction(ids: string[], config: BulkActionConfig) {
		bulkConfirmTableAction(ids, config, {
			setLoading: (key, loading) => (isBulkLoading[key] = loading),
			onComplete: () => refreshContainers(),
			clearSelection: () => setSelectedIds([])
		});
	}

	function handleBulkStart(ids: string[]) {
		const title =
			ids.length === 1
				? m.containers_bulk_start_confirm_title_one()
				: m.containers_bulk_start_confirm_title({ count: ids.length });
		const message =
			ids.length === 1
				? m.containers_bulk_start_confirm_message_one()
				: m.containers_bulk_start_confirm_message({ count: ids.length });
		runBulkAction(ids, {
			title: () => title,
			message: () => message,
			label: m.common_start(),
			loadingKey: 'start',
			run: (id, environmentId) => containerService.startContainer(id, environmentId),
			success: (count) => (count === 1 ? m.containers_start_success() : m.containers_bulk_start_success({ count })),
			partial: (success, total, failed) => m.containers_bulk_start_partial({ success, total, failed }),
			failure: () => m.containers_start_failed()
		});
	}

	function handleBulkStop(ids: string[]) {
		const title =
			ids.length === 1
				? m.containers_bulk_stop_confirm_title_one()
				: m.containers_bulk_stop_confirm_title({ count: ids.length });
		const message =
			ids.length === 1
				? m.containers_bulk_stop_confirm_message_one()
				: m.containers_bulk_stop_confirm_message({ count: ids.length });
		runBulkAction(ids, {
			title: () => title,
			message: () => message,
			label: m.common_stop(),
			loadingKey: 'stop',
			run: (id, environmentId) => containerService.stopContainer(id, environmentId),
			success: (count) => (count === 1 ? m.containers_stop_success() : m.containers_bulk_stop_success({ count })),
			partial: (success, total, failed) => m.containers_bulk_stop_partial({ success, total, failed }),
			failure: () => m.containers_stop_failed()
		});
	}

	function handleBulkRestart(ids: string[]) {
		const title =
			ids.length === 1
				? m.containers_bulk_restart_confirm_title_one()
				: m.containers_bulk_restart_confirm_title({ count: ids.length });
		const message =
			ids.length === 1
				? m.containers_bulk_restart_confirm_message_one()
				: m.containers_bulk_restart_confirm_message({ count: ids.length });
		runBulkAction(ids, {
			title: () => title,
			message: () => message,
			label: m.common_restart(),
			loadingKey: 'restart',
			run: (id, environmentId) => containerService.restartContainer(id, environmentId),
			success: (count) => (count === 1 ? m.containers_restart_success() : m.containers_bulk_restart_success({ count })),
			partial: (success, total, failed) => m.containers_bulk_restart_partial({ success, total, failed }),
			failure: () => m.containers_restart_failed()
		});
	}

	function handleBulkUpdate(validIds: string[], allIds: string[]) {
		const updateScope = scope();
		const tracksActivities = environmentStore.shown.every((env) => hasPermission('activities:list', env.id));
		const totalCount = allIds.length;
		const filteredCount = validIds.length;
		let message =
			filteredCount === 1
				? m.containers_bulk_update_confirm_message_one()
				: m.containers_bulk_update_confirm_message({ count: filteredCount });
		if (filteredCount < totalCount) {
			message =
				filteredCount === 1
					? m.containers_bulk_update_filtered_confirm_message_one({ totalCount })
					: m.containers_bulk_update_filtered_confirm_message({ filteredCount, totalCount });
		}

		const title =
			filteredCount === 1 ? m.update_container() : m.containers_bulk_update_confirm_title({ count: filteredCount });
		bulkConfirmAndRun({
			ids: validIds,
			title,
			message,
			confirmLabel: m.common_update(),
			destructive: false,
			...bulkContainerUpdateOptions(onUpdateAccepted),
			setLoading: (loading) => {
				isBulkLoading['update'] = loading;
			},
			onComplete: () =>
				canRefreshUpdates() && updateScope === scope() && !tracksActivities ? refreshContainers() : undefined,
			clearSelection: () => setSelectedIds([])
		});
	}

	function handleBulkRemove(ids: string[]) {
		const title =
			ids.length === 1
				? m.common_remove_title({ resource: m.container() })
				: m.containers_bulk_remove_confirm_title({ count: ids.length });
		const message =
			ids.length === 1
				? m.containers_bulk_remove_confirm_message_one()
				: m.containers_bulk_remove_confirm_message({ count: ids.length });
		bulkConfirmAndRun({
			ids,
			title,
			message,
			confirmLabel: m.common_remove(),
			destructive: true,
			checkboxes: [
				{ id: 'force', label: m.containers_remove_force_label(), initialState: false },
				{ id: 'volumes', label: m.containers_remove_volumes_label(), initialState: false }
			],
			runInEnvironment: (id, environmentId, checkboxStates) =>
				containerService.deleteContainer(id, {
					force: !!checkboxStates['force'],
					volumes: !!checkboxStates['volumes'],
					environmentId
				}),
			messages: {
				success: (count) => (count === 1 ? m.containers_remove_success() : m.containers_bulk_remove_success({ count })),
				partial: (success, total, failed) => m.containers_bulk_remove_partial({ success, total, failed }),
				failure: () => m.containers_remove_failed()
			},
			setLoading: (loading) => {
				isBulkLoading.remove = loading;
			},
			onComplete: () => refreshContainers(),
			clearSelection: () => setSelectedIds([])
		});
	}

	return {
		performContainerAction,
		handleRemoveContainer,
		handleUpdateContainer,
		handleRedeployContainer,
		handleBulkStart,
		handleBulkStop,
		handleBulkRestart,
		handleBulkRemove,
		handleBulkUpdate
	};
}
