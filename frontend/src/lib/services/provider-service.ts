import type {
	Provider,
	ProviderDefinition,
	ProviderInput,
	ProviderMutationResponse,
	ProviderPreset,
	ProviderTestInput,
	ProviderTestResult,
	ProviderUpdate
} from '#lib/types/provider.js';

import BaseAPIService from './api-service.js';

class ProviderService extends BaseAPIService {
	async list(): Promise<Provider[]> {
		const response = await this.api.get<{ data?: Provider[] }>('/variables/providers');
		return response.data.data ?? [];
	}

	async presets(): Promise<ProviderPreset[]> {
		const response = await this.api.get<{ data?: ProviderPreset[] }>('/variables/providers/presets');
		return response.data.data ?? [];
	}

	async validateDefinition(definition: string): Promise<ProviderDefinition> {
		const response = await this.api.post<{ data: ProviderDefinition }>('/variables/providers/validate', { definition });
		return response.data.data;
	}

	async create(dto: ProviderInput): Promise<ProviderMutationResponse> {
		const response = await this.api.post<{ data?: ProviderMutationResponse }>('/variables/providers', dto);
		return response.data.data ?? {};
	}

	async update(id: string, dto: ProviderUpdate): Promise<ProviderMutationResponse> {
		const response = await this.api.patch<{ data?: ProviderMutationResponse }>(
			`/variables/providers/${encodeURIComponent(id)}`,
			dto
		);
		return response.data.data ?? {};
	}

	async delete(id: string): Promise<ProviderMutationResponse> {
		const response = await this.api.delete<{ data?: ProviderMutationResponse }>(
			`/variables/providers/${encodeURIComponent(id)}`
		);
		return response.data.data ?? {};
	}

	async refresh(id: string): Promise<ProviderMutationResponse> {
		const response = await this.api.post<{ data?: ProviderMutationResponse }>(
			`/variables/providers/${encodeURIComponent(id)}/refresh`
		);
		return response.data.data ?? {};
	}

	async test(dto: ProviderTestInput): Promise<ProviderTestResult> {
		const response = await this.api.post<{ data: ProviderTestResult }>('/variables/providers/test', dto);
		return response.data.data;
	}
}

export const providerService = new ProviderService();
