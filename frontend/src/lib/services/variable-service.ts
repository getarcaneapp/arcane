import type { GlobalVariable, GlobalVariableBody, GlobalVariableMutationResponse } from '@getarcaneapp/types';

import BaseAPIService from './api-service';

class VariableService extends BaseAPIService {
	async list(): Promise<GlobalVariable[]> {
		const response = await this.api.get<{ data?: GlobalVariable[] }>('/variables');
		return response.data?.data ?? [];
	}

	async create(dto: GlobalVariableBody): Promise<GlobalVariableMutationResponse> {
		const response = await this.api.post<{ data?: GlobalVariableMutationResponse }>('/variables', dto);
		return response.data?.data ?? {};
	}

	async createMany(dtos: GlobalVariableBody[]): Promise<GlobalVariableMutationResponse> {
		let last: GlobalVariableMutationResponse = {};
		for (const dto of dtos) {
			last = await this.create(dto);
		}
		return last;
	}

	async update(id: string, dto: GlobalVariableBody): Promise<GlobalVariableMutationResponse> {
		const response = await this.api.patch<{ data?: GlobalVariableMutationResponse }>(
			`/variables/${encodeURIComponent(id)}`,
			dto
		);
		return response.data?.data ?? {};
	}

	async delete(id: string): Promise<GlobalVariableMutationResponse> {
		const response = await this.api.delete<{ data?: GlobalVariableMutationResponse }>(
			`/variables/${encodeURIComponent(id)}`
		);
		return response.data?.data ?? {};
	}
}

export const variableService = new VariableService();
