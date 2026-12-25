import type { Paginated } from '#lib/types/base.js';
import type { Template, TemplateContent, TemplateRegistry, TemplateRemoteRegistry } from '#lib/types/template.js';
import type { SearchPaginationSortRequest } from '#lib/types/ui/pagination.js';
import type {
	TemplateCreate,
	TemplateRegistryCreate,
	TemplateRegistryUpdate,
	TemplateUpdate
} from '#lib/types/ui/template.js';
import { transformPaginationParams } from '#lib/utils/tables.js';

import BaseAPIService from './api-service';

class TemplateService extends BaseAPIService {
	async getTemplates(options?: SearchPaginationSortRequest): Promise<Paginated<Template>> {
		const params = transformPaginationParams(options);
		const response = await this.api.get<Paginated<Template>>('/templates', { params });
		return response.data;
	}

	async getAllTemplates(): Promise<Template[]> {
		const response = await this.api.get<{ data?: Template[] }>('/templates/all');
		return response.data?.data ?? [];
	}

	async getTemplateContent(id: string): Promise<TemplateContent> {
		const encodedId = encodeURIComponent(id);
		const response = await this.api.get<{ data: TemplateContent }>(`/templates/${encodedId}/content`);
		return response.data?.data;
	}

	async download(id: string): Promise<Template> {
		const response = await this.api.post<{ data: Template }>(`/templates/${encodeURIComponent(id)}`, undefined, {
			params: { action: 'download' }
		});
		return response.data?.data;
	}

	async getDefaultTemplates(): Promise<{
		composeTemplate: string;
		swarmStackTemplate: string;
		swarmStackEnvTemplate: string;
		envTemplate: string;
	}> {
		const response = await this.api.get<{
			data?: Partial<{
				composeTemplate: string;
				swarmStackTemplate: string;
				swarmStackEnvTemplate: string;
				envTemplate: string;
			}>;
		}>('/templates/default');
		const data = response.data?.data;
		return {
			composeTemplate: data?.composeTemplate ?? '',
			swarmStackTemplate: data?.swarmStackTemplate ?? '',
			swarmStackEnvTemplate: data?.swarmStackEnvTemplate ?? '',
			envTemplate: data?.envTemplate ?? ''
		};
	}

	async saveDefaultTemplates(composeContent: string, envContent: string): Promise<void> {
		await this.api.post('/templates/default', {
			composeContent,
			envContent
		});
	}

	async getRegistries(): Promise<TemplateRegistry[]> {
		const response = await this.api.get<{ data?: TemplateRegistry[]; registries?: TemplateRegistry[] }>(
			'/templates/registries'
		);
		const out = response.data?.data ?? response.data?.registries ?? response.data;
		return Array.isArray(out) ? out : [];
	}

	async addRegistry(registry: TemplateRegistryCreate): Promise<TemplateRegistry> {
		const response = await this.api.post<{ data?: TemplateRegistry }>('/templates/registries', registry);
		return response.data?.data ?? (response.data as TemplateRegistry);
	}

	async updateRegistry(id: string, registry: TemplateRegistryUpdate): Promise<void> {
		await this.api.patch(`/templates/registries/${id}`, registry);
	}

	async fetchRegistry(url: string): Promise<TemplateRemoteRegistry> {
		const response = await this.api.get<{ data?: TemplateRemoteRegistry }>(
			`/templates/fetch?url=${encodeURIComponent(url)}`
		);
		const manifest = response.data?.data ?? (response.data as TemplateRemoteRegistry);
		if (!manifest || typeof manifest !== 'object' || !manifest.name || !Array.isArray(manifest.templates)) {
			throw new Error('Invalid registry format: missing required fields (name, templates)');
		}
		return manifest;
	}

	async deleteRegistry(id: string): Promise<void> {
		await this.api.delete(`/templates/registries/${id}`);
	}

	async updateTemplate(id: string, template: TemplateUpdate): Promise<Template> {
		const response = await this.api.patch<{ data: Template }>(`/templates/${encodeURIComponent(id)}`, template);
		return response.data?.data;
	}

	async deleteTemplate(id: string): Promise<void> {
		await this.api.delete(`/templates/${encodeURIComponent(id)}`);
	}

	async createTemplate(template: TemplateCreate): Promise<Template> {
		const response = await this.api.post<{ data: Template }>('/templates', template);
		return response.data?.data;
	}
}

export const templateService = new TemplateService();
