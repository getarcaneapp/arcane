import type {
	BackupRepositoryStats,
	DiscoverVolumeBackupsResponse,
	ProjectBackupVolume,
	ProjectVolume,
	RemoteDestination,
	SystemBackupRun,
	SystemVolumeBackupHistoryEntry,
	UpdateBackupPolicy,
	VolumeBackupEntry
} from '@getarcaneapp/types';
import { toast } from 'svelte-sonner';

import { m } from '#lib/paraglide/messages.js';
import { APIError } from '#lib/services/api-service.js';
import { systemBackupService } from '#lib/services/system-backup-service.js';
import { volumeBackupService } from '#lib/services/volume-backup-service.js';
import { LOCAL_DOCKER_ENVIRONMENT_ID } from '#lib/stores/environment.store.svelte.js';
import userStore from '#lib/stores/user-store.svelte.js';
import type { BackupPolicy, BackupRun } from '#lib/types/ui/backup.js';
import { GLOBAL_SCOPE } from '#lib/types/ui/role.js';
import { extractApiErrorMessage } from '#lib/utils/api.js';
import { tryCatch } from '#lib/utils/try-catch.js';

export function backupStatusLabel(status: SystemBackupRun['status']): string {
	if (status === 'succeeded') return m.volume_backup_status_succeeded();
	if (status === 'failed') return m.common_failed();
	return m.common_running();
}

export function backupStatusVariant(status: SystemBackupRun['status']): 'green' | 'red' | 'blue' {
	if (status === 'succeeded') return 'green';
	if (status === 'failed') return 'red';
	return 'blue';
}

export function backupTriggerLabel(trigger: SystemBackupRun['trigger']): string {
	if (trigger === 'scheduled') return m.backups_trigger_scheduled();
	if (trigger === 'safety') return m.backups_trigger_safety();
	if (trigger === 'discovered') return m.discovered();
	if (trigger === 'manager') return m.manager();
	return m.backups_trigger_manual();
}

// System is only ever Arcane's own backups; the global project and volume policies' backups are projects' and volumes'.
export function backupManagementLabel(type?: SystemVolumeBackupHistoryEntry['type']): string {
	if (type === 'system') return m.system();
	if (type === 'project') return m.project();
	return m.resource_volume_cap();
}

export function backupManagementFilterOptions() {
	return [
		{ label: m.system(), value: 'system' },
		{ label: m.project(), value: 'project' },
		{ label: m.resource_volume_cap(), value: 'volume' }
	];
}

export function backupDestinationLabel(destination: SystemBackupRun['destination']): string {
	if (destination === 'local_s3') return m.backups_destination_local_remote();
	if (destination === 's3') return m.backups_destination_remote();
	return m.local();
}

export function backupDestinationFromFlags(localEnabled: boolean, s3Enabled: boolean): SystemBackupRun['destination'] {
	if (!s3Enabled) return 'local';
	return localEnabled ? 'local_s3' : 's3';
}

export function backupDestinationName(item: Pick<BackupRun, 's3DestinationId' | 's3DestinationName'>): string {
	return item.s3DestinationName || item.s3DestinationId || '';
}

export function backupDestinationDisplay(
	item: Pick<BackupRun, 'destination' | 's3DestinationId' | 's3DestinationName'>
): string {
	const label = backupDestinationLabel(item.destination);
	const name = backupDestinationName(item);
	return name && item.destination !== 'local' ? `${label} · ${name}` : label;
}

export function backupPolicyDestinationDisplay(policy: {
	localEnabled: boolean;
	s3Enabled: boolean;
	s3DestinationName?: string;
}): string {
	const label = backupDestinationLabel(backupDestinationFromFlags(policy.localEnabled, policy.s3Enabled));
	return policy.s3DestinationName ? `${label} · ${policy.s3DestinationName}` : label;
}

export function backupDestinationOptions(hasRemoteDestinations: boolean, descriptions = false) {
	const local = {
		label: m.volume_backup_destination_local(),
		value: 'local',
		description: descriptions ? m.volume_backup_destination_local_description() : undefined
	};
	if (!hasRemoteDestinations) return [local];
	return [
		local,
		{
			label: m.volume_backup_destination_remote(),
			value: 's3',
			description: descriptions ? m.volume_backup_destination_remote_description() : undefined
		},
		{
			label: m.backups_destination_local_remote(),
			value: 'local_s3',
			description: descriptions ? m.volume_backup_destination_local_remote_description() : undefined
		}
	];
}

export const remoteDestinationTypeLabels = { s3: m.backups_destination_s3, sftp: m.sftp, google_drive: m.google_drive };

export function remoteDestinationOptions(destinations: RemoteDestination[]) {
	return destinations.map((item) => ({
		label: item.name,
		value: item.id,
		description: item.bucket || item.endpoint || item.prefix
	}));
}

export function backupPolicyDestinationValues(destination: SystemBackupRun['destination'], s3DestinationId: string) {
	return {
		localEnabled: destination !== 's3',
		s3Enabled: destination !== 'local',
		s3DestinationId: destination === 'local' ? '' : s3DestinationId
	};
}

export function backupPolicyUpdateFromPolicy(policy: BackupPolicy, includeStopContainers = false): UpdateBackupPolicy {
	return {
		id: policy.id,
		enabled: policy.enabled,
		schedule: policy.schedule,
		retentionCount: policy.retentionCount,
		localEnabled: policy.localEnabled,
		s3Enabled: policy.s3Enabled,
		s3DestinationId: policy.s3DestinationId ?? '',
		...(includeStopContainers ? { stopContainers: policy.stopContainers ?? false } : {})
	};
}

export async function discoverDestinationBackups(destinationId: string): Promise<void> {
	const policiesResult = await tryCatch(systemBackupService.getPolicies());
	if (policiesResult.error !== null || !policiesResult.data.recoveryKeyStored) return;
	const systemResult = await tryCatch(systemBackupService.discover(destinationId, ''));
	if (systemResult.error === null && systemResult.data > 0) {
		toast.success(
			systemResult.data === 1
				? m.system_backups_discovered_one()
				: m.system_backups_discovered({ count: systemResult.data })
		);
	}
	if (userStore.hasPermission('system-backups:update', GLOBAL_SCOPE)) {
		const projectResult = await tryCatch(systemBackupService.discoverProjectBackups(destinationId));
		if (projectResult.error !== null) {
			toast.error(m.failed_to_discover_project_backups(), { description: extractApiErrorMessage(projectResult.error) });
		} else {
			if (projectResult.data.count > 0) {
				toast.success(
					projectResult.data.count === 1
						? m.found_project_backups_one()
						: m.found_project_backups({ count: projectResult.data.count })
				);
			}
			for (const failure of projectResult.data.errors ?? []) {
				toast.warning(m.failed_to_discover_project_backups(), { description: failure });
			}
		}
	}
	const volumeResult = await tryCatch(volumeBackupService.discoverBackups(destinationId, LOCAL_DOCKER_ENVIRONMENT_ID));
	if (volumeResult.error === null) {
		if (volumeResult.data.count > 0) {
			toast.success(
				volumeResult.data.count === 1
					? m.volume_backups_discovered_one()
					: m.volume_backups_discovered({ count: volumeResult.data.count })
			);
		}
		for (const failure of volumeResult.data.errors ?? []) {
			toast.warning(m.volume_backups_discover_failed(), { description: failure });
		}
	} else {
		toast.error(volumeResult.error instanceof Error ? volumeResult.error.message : m.volume_backups_discover_failed());
	}
}

// Finds backups whose rows are missing on each S3 destination, and in local storage when `local` is set, such as after
// a recovery key is imported following the loss of Arcane's data volume. Local project discovery runs first, so the S3
// scans add their copies to the rows it records instead of racing it.
export async function runAutomaticBackupDiscovery(
	destinations: { id: string }[],
	{ local }: { local: boolean }
): Promise<boolean> {
	const discover = (found: Promise<number>, failed: () => string) =>
		found.catch((error: unknown) => {
			if (!(error instanceof APIError && error.status === 409)) {
				toast.error(failed(), { description: extractApiErrorMessage(error) });
			}
			return 0;
		});
	const discoverVolumes = (destinationId: string, destination: Exclude<VolumeBackupEntry['destination'], 'local_s3'>) =>
		discover(
			volumeBackupService
				.discoverBackups(destinationId, LOCAL_DOCKER_ENVIRONMENT_ID, destination)
				.then((result) => result.count),
			m.volume_backups_discover_failed
		);
	const discoverSystem = async () => {
		let found = local
			? await discover(systemBackupService.discover('', '', 'local'), m.system_backups_discover_failed)
			: 0;
		for (const item of destinations) {
			found += await discover(systemBackupService.discover(item.id, ''), m.system_backups_discover_failed);
		}
		return found;
	};
	const reportProjectDiscovery = ({ count, errors }: DiscoverVolumeBackupsResponse) => {
		for (const failure of errors ?? []) {
			toast.warning(m.failed_to_discover_project_backups(), { description: failure });
		}
		return count;
	};
	const localProjects = local
		? await discover(
				systemBackupService.discoverProjectBackups('', 'local').then(reportProjectDiscovery),
				m.failed_to_discover_project_backups
			)
		: 0;
	const counts = await Promise.all([
		discoverSystem(),
		...(local ? [discoverVolumes('', 'local')] : []),
		...destinations.flatMap((item) => [
			discover(
				systemBackupService.discoverProjectBackups(item.id).then(reportProjectDiscovery),
				m.failed_to_discover_project_backups
			),
			discoverVolumes(item.id, 's3')
		])
	]);
	return localProjects > 0 || counts.some((count) => count > 0);
}

// restorableVolumes lists the volumes whose data a project backup holds, as the volume checklist shows them.
export function restorableVolumes(volumes: ProjectBackupVolume[]): ProjectVolume[] {
	return volumes
		.filter((volume) => volume.included)
		.map((volume) => ({ key: volume.key, name: volume.name, kind: volume.kind ?? 'named', included: true }));
}

export function backupStorageTotals(repositories: BackupRepositoryStats[]) {
	return repositories.reduce(
		(totals, repository) => ({
			storedBytes: totals.storedBytes + repository.storedBytes,
			rawBytes: totals.rawBytes + repository.rawBytes,
			logicalBytes: totals.logicalBytes + repository.logicalBytes,
			snapshotCount: totals.snapshotCount + repository.snapshotCount
		}),
		{ storedBytes: 0, rawBytes: 0, logicalBytes: 0, snapshotCount: 0 }
	);
}

export type BackupStorageMetrics = {
	totalBytes: number;
	storedBytes: number;
	compressionBytes: number;
	deduplicationBytes: number;
	compressionRatio: number;
	deduplicationRatio: number;
};

export function backupStorageMetrics(
	stats: Pick<BackupRepositoryStats, 'storedBytes' | 'rawBytes' | 'logicalBytes'>
): BackupStorageMetrics {
	const rawBytes = Math.max(stats.rawBytes, stats.storedBytes);
	const totalBytes = Math.max(stats.logicalBytes, rawBytes);
	return {
		totalBytes,
		storedBytes: stats.storedBytes,
		compressionBytes: rawBytes - stats.storedBytes,
		deduplicationBytes: totalBytes - rawBytes,
		compressionRatio: stats.storedBytes > 0 ? rawBytes / stats.storedBytes : 1,
		deduplicationRatio: rawBytes > 0 ? totalBytes / rawBytes : 1
	};
}

export function refreshBackupHistory(refresh: Promise<unknown>): void {
	void tryCatch(refresh).then((result) => {
		if (result.error === null) return;
		toast.error(m.common_refresh_failed({ resource: m.backup_history() }), {
			description: extractApiErrorMessage(result.error)
		});
	});
}

export function backupBulkRemoveOptions(count: number) {
	const title =
		count === 1
			? m.common_remove_title({ resource: m.volumes_workspace_backup() })
			: m.remove_selected_backups_title({ count });
	const success =
		count === 1
			? m.common_remove_success({ resource: m.volumes_workspace_backup() })
			: m.common_bulk_remove_success({ count, resource: m.backups() });
	const failure =
		count === 1
			? m.common_remove_failed({ resource: m.volumes_workspace_backup() })
			: m.common_bulk_remove_failed({ count, resource: m.backups() });
	return {
		title,
		message: count === 1 ? m.remove_selected_backups_message_one() : m.remove_selected_backups_message(),
		confirmLabel: m.common_remove(),
		destructive: true,
		messages: {
			success: () => success,
			partial: (success: number, total: number, failed: number) =>
				m.common_bulk_remove_partial({ success, total, failed, resource: m.backups() }),
			failure: () => failure
		},
		// Backup deletes hold a lease, so concurrent ones would reject each other.
		sequential: true
	};
}
