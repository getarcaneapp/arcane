import type {
	BackupRestoreSelection,
	BackupRunAccepted,
	BackupStorageStats,
	CreateSystemBackupRequest,
	DiscoverVolumeBackupsResponse,
	GlobalProjectBackupOption,
	GlobalProjectBackupPolicyCollection,
	MessageResponse,
	PaginatedBackupFileEntry,
	PaginatedSystemBackupRun,
	PaginatedSystemVolumeBackupHistoryEntry,
	RunSystemVolumeBackupsRequest,
	SystemBackupOption,
	SystemBackupPolicyCollection,
	SystemBackupRecoveryKey,
	SystemBackupRecoveryKeyCheck,
	SystemBackupRun,
	SystemVolumeBackupOption,
	SystemVolumeBackupPolicyCollection,
	UpdateGlobalProjectBackupPolicy,
	UpdateSystemBackupPolicy,
	UpdateSystemVolumeBackupPolicy
} from '@getarcaneapp/types';

import type { BackupFileBrowseRequest } from '#lib/types/ui/backup.js';
import type { SearchPaginationSortRequest } from '#lib/types/ui/pagination.js';
import { transformPaginationParams } from '#lib/utils/tables.js';

import BaseAPIService, { type APIRequestConfig } from './api-service';

class SystemBackupService extends BaseAPIService {
	async list(options?: SearchPaginationSortRequest): Promise<PaginatedSystemBackupRun> {
		const response = await this.api.get<PaginatedSystemBackupRun>('/backups', {
			params: transformPaginationParams(options)
		});
		return response.data;
	}

	async listManagerHistory(
		options?: SearchPaginationSortRequest,
		config?: APIRequestConfig
	): Promise<PaginatedSystemVolumeBackupHistoryEntry> {
		const response = await this.api.get<PaginatedSystemVolumeBackupHistoryEntry>('/backups/history', {
			...config,
			params: transformPaginationParams(options)
		});
		return response.data;
	}

	async listHistory(
		environmentId: string,
		options?: SearchPaginationSortRequest,
		config?: APIRequestConfig
	): Promise<PaginatedSystemVolumeBackupHistoryEntry> {
		const response = await this.api.get<PaginatedSystemVolumeBackupHistoryEntry>(
			`/agents/${environmentId}/backups/history`,
			{
				...config,
				params: transformPaginationParams(options)
			}
		);
		return response.data;
	}

	async getStorageStats(environmentId: string, config?: APIRequestConfig): Promise<BackupStorageStats> {
		return this.handleResponse(this.api.get(`/agents/${environmentId}/backups/stats`, config));
	}

	async refreshStorageStats(environmentId: string, config?: APIRequestConfig): Promise<BackupStorageStats> {
		return this.handleResponse(this.api.post(`/agents/${environmentId}/backups/stats/refresh`, undefined, config));
	}

	async getSystemVolumeConfig(): Promise<SystemVolumeBackupPolicyCollection> {
		return this.handleResponse(this.api.get('/backups/volumes/config'));
	}

	async updateSystemVolumeConfig(
		policies: UpdateSystemVolumeBackupPolicy[]
	): Promise<SystemVolumeBackupPolicyCollection> {
		return this.handleResponse(this.api.put('/backups/volumes/config', { policies }));
	}

	async listSystemVolumeOptions(): Promise<SystemVolumeBackupOption[]> {
		return this.handleResponse(this.api.get('/backups/volumes/options'));
	}

	async runSystemVolumeBackups(request: RunSystemVolumeBackupsRequest = {}): Promise<BackupRunAccepted> {
		return this.handleResponse(this.api.post('/backups/volumes/run', request));
	}

	async getProjectConfig(): Promise<GlobalProjectBackupPolicyCollection> {
		return this.handleResponse(this.api.get('/backups/projects/config'));
	}

	async updateProjectConfig(policies: UpdateGlobalProjectBackupPolicy[]): Promise<GlobalProjectBackupPolicyCollection> {
		return this.handleResponse(this.api.put('/backups/projects/config', { policies }));
	}

	async listProjectOptions(): Promise<GlobalProjectBackupOption[]> {
		return this.handleResponse(this.api.get('/backups/projects/options'));
	}

	async runProjectBackups(policyId: string): Promise<BackupRunAccepted> {
		return this.handleResponse(this.api.post('/backups/projects/run', { policyId }));
	}

	async discoverProjectBackups(
		s3DestinationId: string,
		destination: 'local' | 's3' = 's3'
	): Promise<DiscoverVolumeBackupsResponse> {
		return this.handleResponse(this.api.post('/backups/projects/discover', { destination, s3DestinationId }));
	}

	async getPolicies(): Promise<SystemBackupPolicyCollection> {
		return this.handleResponse(this.api.get('/backups/policies'));
	}

	async updatePolicies(policies: UpdateSystemBackupPolicy[]): Promise<SystemBackupPolicyCollection> {
		return this.handleResponse(this.api.put('/backups/policies', { policies }));
	}

	async listSystemOptions(): Promise<SystemBackupOption[]> {
		return this.handleResponse(this.api.get('/backups/options'));
	}

	async generateRecoveryKey(): Promise<SystemBackupRecoveryKey> {
		return this.handleResponse(this.api.post('/backups/recovery/key', undefined, { params: { action: 'generate' } }));
	}

	async setRecoveryKey(recoveryKey: string): Promise<{ configured: boolean }> {
		return this.handleResponse(this.api.put('/backups/recovery/key', { recoveryKey }));
	}

	async verifyRecoveryKey(recoveryKey: string): Promise<SystemBackupRecoveryKeyCheck> {
		return this.handleResponse(this.api.post('/backups/recovery/key/verify', { recoveryKey }));
	}

	async create(input: CreateSystemBackupRequest): Promise<SystemBackupRun> {
		return this.handleResponse(this.api.post('/backups', input));
	}

	async restore(environmentId: string, id: string, recoveryKey: string): Promise<void> {
		await this.handleResponse(
			this.api.post(`/agents/${environmentId}/backups/${id}`, { recoveryKey }, { params: { action: 'restore' } })
		);
	}

	async browseFiles(
		environmentId: string,
		id: string,
		recoveryKey: string,
		request: BackupFileBrowseRequest
	): Promise<PaginatedBackupFileEntry> {
		const response = await this.api.post<PaginatedBackupFileEntry>(
			`/agents/${environmentId}/backups/${id}/files/browse`,
			{ recoveryKey },
			{ params: request }
		);
		return response.data;
	}

	async restoreFiles(
		environmentId: string,
		id: string,
		recoveryKey: string,
		selection: BackupRestoreSelection
	): Promise<MessageResponse> {
		return this.handleResponse(
			this.api.post(
				`/agents/${environmentId}/backups/${id}`,
				{ recoveryKey, ...selection },
				{ params: { action: 'restorefiles' } }
			)
		);
	}

	async upload(
		environmentId: string,
		id: string,
		s3DestinationId: string,
		recoveryKey: string
	): Promise<SystemBackupRun> {
		return this.handleResponse(
			this.api.post(`/agents/${environmentId}/backups/${id}/upload`, { s3DestinationId, recoveryKey })
		);
	}

	async delete(environmentId: string, id: string, recoveryKey: string): Promise<void> {
		await this.handleResponse(this.api.delete(`/agents/${environmentId}/backups/${id}`, { data: { recoveryKey } }));
	}

	async discover(
		s3DestinationId: string,
		recoveryKey: string,
		destination: Exclude<SystemBackupRun['destination'], 'local_s3'> = 's3'
	): Promise<number> {
		return this.handleResponse(this.api.post('/backups/discover', { destination, s3DestinationId, recoveryKey }));
	}
}

export const systemBackupService = new SystemBackupService();
