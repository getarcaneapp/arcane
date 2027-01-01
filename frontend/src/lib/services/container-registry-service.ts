import type {
	ContainerRegistry,
	ContainerRegistryBody,
	ContainerRegistryPullUsageResponse,
	MessageResponse,
	PaginatedContainerRegistry,
	PaginatedContainerRegistryRepository,
	PaginatedContainerRegistryRepositoryTag
} from '@getarcaneapp/types';

import type {
	ContainerRegistryRepositoryRow,
	ContainerRegistryRepositoryTagRow
} from '#lib/types/ui/containerregistry.js';
import type { Paginated, SearchPaginationSortRequest } from '#lib/types/ui/pagination.js';
import type { HelperImage } from '#lib/utils/registry.js';
import { transformPaginationParams } from '#lib/utils/tables.js';

import BaseAPIService from './api-service';

class ContainerRegistryService extends BaseAPIService {
	async getRegistries(options?: SearchPaginationSortRequest): Promise<PaginatedContainerRegistry> {
		const params = transformPaginationParams(options);
		const res = await this.api.get<PaginatedContainerRegistry>('/registries', { params });
		return res.data;
	}

	async getRegistry(id: string): Promise<ContainerRegistry> {
		return this.handleResponse(this.api.get(`/registries/${id}`));
	}

	async getHelperImageVersions(
		environmentId: string,
		image: HelperImage,
		registry: string
	): Promise<{ latest: string; versions: string[] }> {
		return this.handleResponse(
			this.api.get(`/agents/${environmentId}/registries/${image}/versions`, { params: { registry } })
		);
	}

	async getPullUsage(): Promise<ContainerRegistryPullUsageResponse> {
		return this.handleResponse(this.api.get('/registries/usage'));
	}

	async createRegistry(registry: ContainerRegistryBody): Promise<ContainerRegistry> {
		return this.handleResponse(this.api.post(`/registries`, registry));
	}

	async updateRegistry(id: string, registry: ContainerRegistryBody): Promise<ContainerRegistry> {
		return this.handleResponse(this.api.patch(`/registries/${id}`, registry));
	}

	async deleteRegistry(id: string): Promise<void> {
		return this.handleResponse(this.api.delete(`/registries/${id}`));
	}

	async testRegistry(id: string): Promise<MessageResponse> {
		return this.handleResponse(this.api.post(`/registries/${id}`, undefined, { params: { action: 'test' } }));
	}

	async getRepositories(
		id: string,
		options?: SearchPaginationSortRequest
	): Promise<Paginated<ContainerRegistryRepositoryRow>> {
		const params = transformPaginationParams(options);
		const res = await this.api.get<PaginatedContainerRegistryRepository>(`/registries/${id}/repositories`, {
			params
		});
		const page: PaginatedContainerRegistryRepository = res.data;
		return { ...page, data: page.data.map((repository) => ({ ...repository, id: repository.name })) };
	}

	async getTags(
		id: string,
		repository: string,
		options?: SearchPaginationSortRequest
	): Promise<Paginated<ContainerRegistryRepositoryTagRow>> {
		const params = { ...transformPaginationParams(options), repository };
		const res = await this.api.get<PaginatedContainerRegistryRepositoryTag>(`/registries/${id}/tags`, { params });
		const page: PaginatedContainerRegistryRepositoryTag = res.data;
		return { ...page, data: page.data.map((tag) => ({ ...tag, id: tag.name })) };
	}

	async deleteTag(id: string, repository: string, tag: string): Promise<{ digest: string }> {
		return this.handleResponse(this.api.delete(`/registries/${id}/tags`, { params: { repository, tag } }));
	}
}

export const containerRegistryService = new ContainerRegistryService();
