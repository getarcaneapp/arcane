import { DownloadIcon, InfoIcon, type IconType } from '#lib/icons/index.js';
import { m } from '#lib/paraglide/messages.js';
import type { BackupRun } from '#lib/types/ui/backup.js';
import { backupDestinationDisplay, backupManagementLabel, backupTriggerLabel } from '#lib/utils/backups.js';
import { bytes } from '#lib/utils/formatting.js';

import type { ColumnSpec, MobileFieldVisibility } from './arcane-table.types.svelte';

export function backupRunColumns<T extends BackupRun>(cells: {
	status: ColumnSpec<T>['cell'];
	trigger: ColumnSpec<T>['cell'];
	destination: ColumnSpec<T>['cell'];
	size: ColumnSpec<T>['cell'];
}): ColumnSpec<T>[] {
	return [
		{ accessorKey: 'status', title: m.common_status(), sortable: true, cell: cells.status },
		{ accessorKey: 'trigger', title: m.volume_backup_trigger(), sortable: true, cell: cells.trigger },
		{ accessorKey: 'destination', title: m.backups_destination_label(), sortable: true, cell: cells.destination },
		{ accessorKey: 'size', title: m.common_size(), sortable: true, cell: cells.size }
	];
}

export function backupRunMobileFields() {
	return [
		{ id: 'status', label: m.common_status(), defaultVisible: true },
		{ id: 'trigger', label: m.volume_backup_trigger(), defaultVisible: true },
		{ id: 'destination', label: m.backups_destination_label(), defaultVisible: true },
		{ id: 'size', label: m.common_size(), defaultVisible: true }
	];
}

export function backupManagementBadge(item: Pick<BackupRun, 'type'>) {
	return { variant: 'purple' as const, text: backupManagementLabel(item.type) };
}

export function backupRunCardFields(visibility: MobileFieldVisibility, triggerIcon: IconType) {
	return {
		trigger: {
			label: m.volume_backup_trigger(),
			getValue: (item: BackupRun) => backupTriggerLabel(item.trigger),
			icon: triggerIcon,
			iconVariant: 'gray' as const,
			show: visibility['trigger'] ?? true
		},
		destination: {
			label: m.backups_destination_label(),
			getValue: (item: BackupRun) => backupDestinationDisplay(item),
			icon: DownloadIcon,
			iconVariant: 'gray' as const,
			show: visibility['destination'] ?? true
		},
		size: {
			label: m.common_size(),
			getValue: (item: BackupRun) => bytes.format(item.size) ?? '-',
			icon: InfoIcon,
			iconVariant: 'gray' as const,
			show: visibility['size'] ?? true
		}
	};
}
