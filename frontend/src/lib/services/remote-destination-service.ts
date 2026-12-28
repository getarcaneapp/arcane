import type {
	PaginatedRemoteDestination,
	RemoteDestination,
	RemoteDestinationAuthorization,
	RemoteDestinationAuthorizationRequest,
	RemoteDestinationBody,
	RemoteDestinationTest
} from '@getarcaneapp/types';

import type { SearchPaginationSortRequest } from '#lib/types/ui/pagination.js';
import { transformPaginationParams } from '#lib/utils/tables.js';

import BaseAPIService from './api-service';

class RemoteDestinationService extends BaseAPIService {
	async list(options?: SearchPaginationSortRequest): Promise<PaginatedRemoteDestination> {
		const params = transformPaginationParams(options);
		const response = await this.api.get<PaginatedRemoteDestination>('/backups/s3', { params });
		return response.data;
	}

	async listAll(): Promise<RemoteDestination[]> {
		return this.handleResponse(this.api.get('/backups/s3/options'));
	}

	async create(destination: RemoteDestinationBody): Promise<RemoteDestination> {
		return this.handleResponse(this.api.post('/backups/s3', destination));
	}

	async update(id: string, destination: RemoteDestinationBody): Promise<RemoteDestination> {
		return this.handleResponse(this.api.patch(`/backups/s3/${id}`, destination));
	}

	async test(id: string, destination?: RemoteDestinationBody): Promise<RemoteDestinationTest> {
		return this.handleResponse(this.api.post(`/backups/s3/${id}`, destination, { params: { action: 'test' } }));
	}

	async testConfiguration(destination: RemoteDestinationBody): Promise<RemoteDestinationTest> {
		return this.handleResponse(this.api.post('/backups/s3/test', destination));
	}

	async authorize(request: RemoteDestinationAuthorizationRequest): Promise<RemoteDestinationAuthorization> {
		return this.handleResponse(this.api.post('/backups/s3/authorize', request));
	}

	async delete(id: string, localOnly = false): Promise<void> {
		await this.handleResponse(this.api.delete(`/backups/s3/${id}`, { params: { localOnly } }));
	}
}

export const remoteDestinationService = new RemoteDestinationService();
