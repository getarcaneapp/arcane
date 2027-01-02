import type { DeploymentSnippet, ManagerDatabaseRequest, ManagersOverview } from '@getarcaneapp/types';

import BaseAPIService from './api-service';

class ManagerService extends BaseAPIService {
	async getOverview(): Promise<ManagersOverview> {
		return this.handleResponse(this.api.get('/managers'));
	}

	async prepare(request: ManagerDatabaseRequest): Promise<void> {
		return this.handleResponse(this.api.post('/managers/database', request));
	}

	async createToken(): Promise<DeploymentSnippet> {
		return this.handleResponse(this.api.post('/managers/token'));
	}
}

export const managerService = new ManagerService();
