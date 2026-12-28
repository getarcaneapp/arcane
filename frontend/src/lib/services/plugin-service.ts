import type {
	EnvironmentSyncStatus,
	InstallOptions,
	PluginInfo,
	PluginStore,
	RegistryChange
} from '@getarcaneapp/types';

import BaseAPIService, { type APIRequestConfig } from './api-service';

class PluginService extends BaseAPIService {
	setSignInProvider(id: string) {
		return this.handleResponse<void>(this.api.put('/plugins/signin', { id }));
	}

	store() {
		return this.handleResponse<PluginStore>(this.api.get('/plugins/store'));
	}

	changeRegistry(url: string, action: RegistryChange['action'], enabled?: boolean) {
		return this.handleResponse<void>(
			this.api.patch('/plugins/store/registries', { url, action, enabled } satisfies RegistryChange)
		);
	}

	upload(file: File) {
		return this.handleResponse<PluginInfo>(
			this.api.post('/plugins/store', file, { headers: { 'Content-Type': 'application/zip' } })
		);
	}

	install(plugin: PluginInfo, grants: Pick<InstallOptions, 'allowRoles' | 'publicRoutes' | 'backgroundPermissions'>) {
		return this.handleResponse<EnvironmentSyncStatus[]>(
			this.api.post(`/plugins/store/${encodeURIComponent(plugin.id)}/install`, {
				permissions: plugin.permissions,
				version: plugin.version ?? '',
				sha256: plugin.sha256,
				registryUrl: plugin.registryUrl,
				...grants,
				sync: plugin.distributed && plugin.enabled && !plugin.sha256
			} satisfies InstallOptions)
		);
	}

	uninstall(id: string, environmentId: string, distributed: boolean) {
		return this.handleResponse<EnvironmentSyncStatus[]>(
			this.api.delete(`/plugins/store/${encodeURIComponent(id)}`, {
				params: { environmentId, distributed }
			})
		);
	}

	list(scope: string, config?: APIRequestConfig) {
		return this.handleResponse<PluginInfo[]>(this.api.get(`/agents/${scope}/plugins`, config));
	}

	page(envId: string, id: string) {
		return this.handleResponse<string>(this.api.get(`/agents/${envId}/plugins/${encodeURIComponent(id)}/page`));
	}

	call(scope: string, id: string, method: string, params: Record<string, unknown>, config?: APIRequestConfig) {
		return this.handleResponse<Record<string, unknown>>(
			this.api.post(
				`/agents/${scope}/plugins/${encodeURIComponent(id)}/api/${encodeURIComponent(method)}`,
				params,
				config
			)
		);
	}
}

export const pluginService = new PluginService();
