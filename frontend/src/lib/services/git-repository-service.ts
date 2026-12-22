import type { Paginated } from '#lib/types/base.js';
import type {
	GitCredential,
	GitCredentialInput,
	GitBranchesResponse,
	GitOpsBrowseResponse,
	GitRepository,
	GitRepositoryTestResponse
} from '#lib/types/gitops.js';
import type { GitRepositoryCreate, GitRepositoryUpdate } from '#lib/types/ui/gitops.js';
import type { SearchPaginationSortRequest } from '#lib/types/ui/pagination.js';
import { transformPaginationParams } from '#lib/utils/tables.js';

import BaseAPIService from './api-service';

class GitRepositoryService extends BaseAPIService {
	async credentials(): Promise<GitCredential[]> {
		return this.handleResponse(this.api.get('/gitops/credentials'));
	}

	async credentialPublicKey(id: string): Promise<string> {
		return this.handleResponse(this.api.get(`/gitops/credentials/${id}/public-key`));
	}

	async saveCredential(input: GitCredentialInput, id?: string): Promise<GitCredential> {
		if (id) return this.handleResponse(this.api.patch(`/gitops/credentials/${id}`, input));
		return this.handleResponse(this.api.post('/gitops/credentials', input));
	}

	async deleteCredential(id: string): Promise<void> {
		return this.handleResponse(this.api.delete(`/gitops/credentials/${id}`));
	}

	async getRepositories(options?: SearchPaginationSortRequest): Promise<Paginated<GitRepository>> {
		const params = transformPaginationParams(options);
		const res = await this.api.get<Paginated<GitRepository>>('/gitops/repositories', { params });
		return res.data;
	}

	async createRepository(repository: GitRepositoryCreate): Promise<GitRepository> {
		return this.handleResponse(this.api.post(`/gitops/repositories`, repository));
	}

	async updateRepository(id: string, repository: GitRepositoryUpdate): Promise<GitRepository> {
		return this.handleResponse(this.api.patch(`/gitops/repositories/${id}`, repository));
	}

	async deleteRepository(id: string): Promise<void> {
		return this.handleResponse(this.api.delete(`/gitops/repositories/${id}`));
	}

	async testRepository(id: string, branch?: string): Promise<GitRepositoryTestResponse> {
		const params = branch ? { action: 'test', branch } : { action: 'test' };
		return this.handleResponse(this.api.post(`/gitops/repositories/${id}`, {}, { params }));
	}

	async getBranches(id: string): Promise<GitBranchesResponse> {
		return this.handleResponse(this.api.get(`/gitops/repositories/${id}/branches`));
	}

	async browseFiles(id: string, branch: string, path?: string): Promise<GitOpsBrowseResponse> {
		const params = { branch, ...(path && { path }) };
		return this.handleResponse(this.api.get(`/gitops/repositories/${id}/files`, { params }));
	}
}

export const gitRepositoryService = new GitRepositoryService();
