import type { EnvironmentSyncStatus } from '#lib/types/env.js';
import type { PluginInfo, PluginStore } from '#lib/types/plugin.js';

import BaseAPIService from './api-service';

class PluginService extends BaseAPIService {
	setSignInProvider(id: string) {
		return this.handleResponse<void>(this.api.put('/plugins/signin', { id }));
	}

	store() {
		return this.handleResponse<PluginStore>(this.api.get('/plugins/store'));
	}

	changeRegistry(url: string, action: 'add' | 'enable' | 'disable' | 'remove', enabled?: boolean) {
		return this.handleResponse<void>(this.api.patch('/plugins/store/registries', { url, action, enabled }));
	}

	upload(file: File) {
		return this.handleResponse<PluginInfo>(
			this.api.post('/plugins/store', file, { headers: { 'Content-Type': 'application/zip' } })
		);
	}

	install(plugin: PluginInfo, allowRoles: boolean, backgroundPermissions?: string[]) {
		return this.handleResponse<EnvironmentSyncStatus[]>(
			this.api.post(`/plugins/store/${encodeURIComponent(plugin.id)}/install`, {
				permissions: plugin.permissions,
				version: plugin.version,
				sha256: plugin.sha256,
				registryUrl: plugin.registryUrl,
				allowRoles,
				sync: plugin.distributed && plugin.enabled && !plugin.sha256,
				backgroundPermissions
			})
		);
	}

	uninstall(id: string, environmentId: string, distributed: boolean) {
		return this.handleResponse<EnvironmentSyncStatus[]>(
			this.api.delete(`/plugins/store/${encodeURIComponent(id)}`, {
				params: { environmentId, distributed }
			})
		);
	}

	list(envId: string) {
		return this.handleResponse<PluginInfo[]>(this.api.get(`/agents/${envId}/plugins`));
	}

	page(envId: string, id: string) {
		return this.handleResponse<string>(this.api.get(`/agents/${envId}/plugins/${encodeURIComponent(id)}/page`));
	}

	call(envId: string, id: string, method: string, params: Record<string, unknown>) {
		return this.handleResponse<Record<string, unknown>>(
			this.api.post(`/agents/${envId}/plugins/${encodeURIComponent(id)}/api/${encodeURIComponent(method)}`, params)
		);
	}
}

export const pluginService = new PluginService();
