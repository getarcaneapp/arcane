import type { ApiKeyCreatedDto } from '#lib/types/apikey.js';
import type { ScimConfig } from '#lib/types/scim.js';

import BaseAPIService from './api-service';

class ScimAPIService extends BaseAPIService {
	async getConfig(): Promise<ScimConfig> {
		return this.handleResponse(this.api.get('/scim/config')) as Promise<ScimConfig>;
	}

	async rotateToken(): Promise<ApiKeyCreatedDto> {
		return this.handleResponse(this.api.post('/scim/token')) as Promise<ApiKeyCreatedDto>;
	}

	async revokeToken(): Promise<void> {
		return this.handleResponse(this.api.delete('/scim/token')) as Promise<void>;
	}
}

export const scimService = new ScimAPIService();
