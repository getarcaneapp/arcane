import { z } from 'zod/v4';

import { m } from '#lib/paraglide/messages.js';
import { LOCAL_DOCKER_ENVIRONMENT_ID } from '#lib/stores/environment.store.svelte.js';
import type { SystemBackupPolicy, SystemVolumeSelectionMode } from '#lib/types/backup.js';

// Arcane generates every recovery key in this format, and the backend rejects anything else.
// Spaces around a pasted key are never part of it.
const requiredRecoveryKey = z
	.string()
	.trim()
	.regex(/^[A-Z2-7]{6}(-[A-Z2-7]{6}){7}$/, { error: () => m.system_backups_recovery_key_required() });
const optionalRecoveryKey = z
	.string()
	.trim()
	.pipe(z.union([z.literal(''), requiredRecoveryKey]));

export function recoveryKeySchema({ optional }: { optional: boolean }) {
	return optional ? optionalRecoveryKey : requiredRecoveryKey;
}

export function selectionIncludesLocal(mode?: SystemVolumeSelectionMode, ids?: string[]): boolean {
	const list = ids ?? [];
	if (mode === 'allowlist') return list.includes(LOCAL_DOCKER_ENVIRONMENT_ID);
	if (mode === 'blocklist') return !list.includes(LOCAL_DOCKER_ENVIRONMENT_ID);
	return true;
}

interface BackupActionContext {
	recoveryKeyStored: boolean;
	remote: boolean;
	localDockerDisabled: boolean;
	policies: SystemBackupPolicy[];
}

export function backupActionSchema({ recoveryKeyStored, remote, localDockerDisabled, policies }: BackupActionContext) {
	const s3DestinationId = z.string().min(1, { error: () => m.volume_backup_s3_destination_required() });

	return z.discriminatedUnion('action', [
		z
			.object({
				action: z.literal('create'),
				backupType: z.enum(['system', 'volume']),
				backupConfiguration: z.string(),
				destination: z.enum(['local', 's3', 'local_s3']),
				s3DestinationId: z.string(),
				selectionMode: z.enum(['all', 'allowlist', 'blocklist']),
				environmentIds: z.array(z.string())
			})
			.superRefine((data, ctx) => {
				const addIssue = (field: keyof typeof data, message: string) =>
					ctx.addIssue({ code: 'custom', message, path: [field] });

				const custom = data.backupConfiguration === 'custom';
				if (custom && data.destination !== 'local' && !data.s3DestinationId) {
					addIssue('s3DestinationId', m.volume_backup_s3_destination_required());
				}
				if (!localDockerDisabled) return;
				if (data.backupType === 'volume') {
					addIssue('backupType', m.local_docker_disabled_backups_unavailable());
				} else if (custom && selectionIncludesLocal(data.selectionMode, data.environmentIds)) {
					addIssue('selectionMode', m.local_docker_disabled_backups_unavailable());
				} else if (!custom) {
					const policy = policies.find((item) => item.id === data.backupConfiguration);
					if (policy && selectionIncludesLocal(policy.selectionMode, policy.environmentIds)) {
						addIssue('backupConfiguration', m.local_docker_disabled_backups_unavailable());
					}
				}
			}),
		z.object({
			action: z.literal('restore'),
			recoveryKey: recoveryKeySchema({ optional: recoveryKeyStored || remote })
		}),
		z.object({ action: z.literal('upload'), s3DestinationId }),
		z.object({ action: z.literal('delete') }),
		z.object({
			action: z.literal('discover'),
			s3DestinationId,
			recoveryKey: recoveryKeySchema({ optional: recoveryKeyStored })
		})
	]);
}

export type BackupActionValues = z.infer<ReturnType<typeof backupActionSchema>>;

export const restoreSelectionSchema = z
	.object({
		paths: z.array(z.string()),
		selectAll: z.boolean(),
		search: z.string().trim()
	})
	.refine((value) => value.selectAll || value.paths.length > 0, {
		error: () => m.common_required(),
		path: ['paths']
	});
