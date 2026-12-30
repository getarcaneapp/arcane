import type { UpdaterResourceResult, UpdaterResult } from '@getarcaneapp/types';
import { toast } from 'svelte-sonner';

import { openConfirmDialog } from '#lib/components/confirm-dialog/index.js';
import { m } from '#lib/paraglide/messages.js';
import BaseAPIService from '#lib/services/api-service.js';
import { imageService } from '#lib/services/image-service.js';
import { userService } from '#lib/services/user-service.js';
import { activityStore } from '#lib/stores/activity.store.svelte.js';
import { activityToastOptions } from '#lib/utils/activity-toast.js';
import { extractApiErrorMessage } from '#lib/utils/api.js';
import { acrossEnvironmentsNote, actAcrossEnvironments, actionEnvironments } from '#lib/utils/environments.js';
import { tryCatch } from '#lib/utils/try-catch.js';

export function applyScopedUpdate(
	type: Extract<UpdaterResourceResult['resourceType'], 'container' | 'project'>,
	id: string,
	environmentId: string
) {
	return imageService.runAutoUpdate({ type, resourceIds: [id] }, environmentId);
}

type ThrowOnUpdateFailureOptions = {
	rejectSkipped?: boolean;
};

export function throwOnUpdateFailure<T extends Pick<UpdaterResult, 'failed' | 'items'>>(
	result: T,
	{ rejectSkipped = false }: ThrowOnUpdateFailureOptions = {}
): T {
	const failedItem = result?.items?.find((item) => item.status === 'failed');
	const blocked = result?.items?.find((item) => item.status === 'blocked');
	if (blocked && !failedItem) {
		throw new Error(blocked.error || m.update_blocked_by_vulnerability_limits());
	}
	if ((result?.failed ?? 0) > 0) {
		throw new Error(failedItem?.error || m.updates_bulk_update_failed());
	}
	if (rejectSkipped) {
		const skipped = result?.items?.find((item) => item.status === 'skipped');
		if (skipped) {
			throw new Error(skipped.error || m.containers_update_skipped_no_reason());
		}
	}
	return result;
}

export function summarizeUpdateResults(results: UpdaterResult[]) {
	if (results.length === 0) return;
	const activityOptions = results.flatMap((result) => activityToastOptions(result.activityId) ?? []);
	let options = activityOptions[0];
	if (activityOptions.length > 1) {
		options = { action: { label: m.activity_view_activity(), onClick: () => activityStore.openCenter() } };
	}
	const items = results.flatMap((result) => result.items ?? []);
	const updated = results.reduce((total, result) => total + (result.updated ?? 0) + (result.restarted ?? 0), 0);
	const blocked = items.find((item) => item.status === 'blocked');
	const failed = Math.max(
		0,
		results.reduce((total, result) => total + (result.failed ?? 0), 0) -
			items.filter((item) => item.status === 'blocked').length
	);

	const blockedOptions = { ...options, description: blocked?.error || m.update_blocked_by_vulnerability_limits() };

	if (failed > 0 && updated > 0) {
		toast.warning(
			updated === 1 ? m.updates_apply_partial_one({ failed }) : m.updates_apply_partial({ updated, failed }),
			blocked ? blockedOptions : options
		);
	} else if (failed > 0) {
		toast.error(
			failed === 1 ? m.updates_apply_failed_one() : m.updates_apply_failed({ failed }),
			blocked ? blockedOptions : options
		);
	} else if (updated > 0 && blocked) {
		toast.warning(updated === 1 ? m.updates_apply_success_one() : m.updates_apply_success({ updated }), blockedOptions);
	} else if (updated > 0) {
		toast.success(updated === 1 ? m.updates_apply_success_one() : m.updates_apply_success({ updated }), options);
	} else if (blocked) {
		toast.warning(m.update_blocked_by_vulnerability_limits(), { ...options, description: blocked.error });
	} else {
		toast.info(m.image_update_up_to_date_title(), options);
	}
}

type ConfirmAndApplyAllUpdatesOptions = {
	setLoading?: (loading: boolean) => void;
	onRefresh?: () => unknown;
};

const MANAGER_ENVIRONMENT_ID = '0';
const SELF_UPGRADE_PROBE_INTERVAL_MS = 2000;
const SELF_UPGRADE_MAX_WAIT_MS = 5 * 60 * 1000;

async function disarmWhenBackendResponds() {
	const deadline = Date.now() + SELF_UPGRADE_MAX_WAIT_MS;
	for (;;) {
		const result = await tryCatch(userService.getCurrentUser());
		if (result.error === null || Date.now() >= deadline) break;
		await new Promise((resolve) => setTimeout(resolve, SELF_UPGRADE_PROBE_INTERVAL_MS));
	}
	BaseAPIService.setUpgradeInProgress(false);
}

export function confirmAndApplyAllUpdates({ setLoading, onRefresh }: ConfirmAndApplyAllUpdatesOptions) {
	const environments = actionEnvironments('image-updates:apply');
	openConfirmDialog({
		title: m.update_all(),
		message: `${m.updates_update_all_confirm_message()} ${acrossEnvironmentsNote(environments)}`.trim(),
		confirm: {
			label: m.update_all(),
			destructive: false,
			action: async () => {
				setLoading?.(true);
				// An unscoped run can pick up Arcane's own container and route it
				// through self-upgrade, restarting this backend. Only the local
				// manager hosts this frontend's API, so only it needs the flag that
				// makes the restart a recoverable reconnect instead of a logout.
				const restartsThisBackend = environments.some((env) => env.id === MANAGER_ENVIRONMENT_ID);
				if (restartsThisBackend) BaseAPIService.setUpgradeInProgress(true);
				try {
					const results = await tryCatch(
						actAcrossEnvironments(environments, (scope, config) => imageService.runAutoUpdate(undefined, scope, config))
					);
					if (results.error !== null) {
						console.error('Update all failed:', results.error);
						toast.error(m.updates_apply_all_failed(), { description: extractApiErrorMessage(results.error) });
						return;
					}
					summarizeUpdateResults(results.data.map(({ value }) => value));
					const refreshed = await tryCatch(Promise.resolve(onRefresh?.()));
					if (refreshed.error !== null) {
						console.error('Update all failed:', refreshed.error);
						toast.error(m.updates_apply_all_failed(), { description: extractApiErrorMessage(refreshed.error) });
					}
				} finally {
					if (restartsThisBackend) void disarmWhenBackendResponds();
					setLoading?.(false);
				}
			}
		}
	});
}

export function summarizeUpdateCheckResult(result: { errorMessage?: string }) {
	const firstError = result.errorMessage?.trim();
	if (firstError) toast.error(firstError || m.containers_check_updates_failed());
	else toast.success(m.images_update_check_completed());
}
