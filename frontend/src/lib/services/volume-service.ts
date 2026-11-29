import type { MessageResponse } from '#lib/types/base.js';
import type { SearchPaginationSortRequest } from '#lib/types/ui/pagination.js';
import type { VolumeCreate, VolumesPaginatedResponse } from '#lib/types/ui/volume.js';
import type { Volume, VolumeUsageResponse, VolumeRename, VolumeSizeInfo } from '#lib/types/volume.js';
import { transformPaginationParams } from '#lib/utils/tables.js';

import BaseAPIService, { type APIRequestConfig } from './api-service';

class VolumeService extends BaseAPIService {
	async getVolumesForEnvironment(
		environmentId: string,
		options?: SearchPaginationSortRequest,
		config?: APIRequestConfig
	): Promise<VolumesPaginatedResponse> {
		const params = transformPaginationParams(options);
		const res = await this.api.get<VolumesPaginatedResponse>(`/agents/${environmentId}/volumes`, { ...config, params });
		return res.data;
	}

	async getVolumeForEnvironment(environmentId: string, volumeName: string): Promise<Volume> {
		return this.handleResponse(this.api.get(`/agents/${environmentId}/volumes/${volumeName}`)) as Promise<Volume>;
	}

	async getVolumeUsage(volumeName: string, environmentId: string): Promise<VolumeUsageResponse> {
		return this.handleResponse(
			this.api.get(`/agents/${environmentId}/volumes/${volumeName}/usage`)
		) as Promise<VolumeUsageResponse>;
	}

	async getVolumeSizes(environmentId: string, config?: APIRequestConfig): Promise<VolumeSizeInfo[]> {
		const res = await this.api.get<{ data: VolumeSizeInfo[] }>(`/agents/${environmentId}/volumes/sizes`, config);
		return res.data.data;
	}

	async refreshVolumeSize(environmentId: string, volumeName: string): Promise<VolumeSizeInfo> {
		return this.handleResponse(
			this.api.post(`/agents/${environmentId}/volumes/${encodeURIComponent(volumeName)}/size/refresh`)
		) as Promise<VolumeSizeInfo>;
	}

	async createVolume(options: VolumeCreate, environmentId: string): Promise<Volume> {
		return this.handleResponse(this.api.post(`/agents/${environmentId}/volumes`, options));
	}

	async renameVolume(sourceName: string, options: VolumeRename, environmentId: string): Promise<Volume> {
		return this.handleResponse(
			this.api.post(`/agents/${environmentId}/volumes/${encodeURIComponent(sourceName)}/rename`, options)
		) as Promise<Volume>;
	}

	async deleteVolume(volumeName: string, environmentId: string): Promise<MessageResponse> {
		return this.handleResponse(this.api.delete(`/agents/${environmentId}/volumes/${volumeName}`));
	}
}

export const volumeService = new VolumeService();
