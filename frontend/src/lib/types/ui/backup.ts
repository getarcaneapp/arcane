import type { PaginatedBackupFileEntry, SystemBackupRun, UpdateBackupPolicy, VolumeBackup } from '@getarcaneapp/types';

export type BackupRun = SystemBackupRun & Partial<Pick<VolumeBackup, 'format' | 'type'>>;

export type BackupPolicy = UpdateBackupPolicy & { id: string };

export type BackupPolicyForm = {
	enabled: boolean;
	schedule: string;
	retentionCount: number | null;
	destination: SystemBackupRun['destination'];
	s3DestinationId: string;
	stopContainers?: boolean;
};

export type BackupFileBrowseRequest = {
	path?: string;
	search?: string;
	start?: number;
	limit?: number;
};

export type BackupFileProvider = {
	browse(request: BackupFileBrowseRequest): Promise<PaginatedBackupFileEntry>;
};

export type BackupFileRootLoadState = 'loading' | 'ready' | 'error';
