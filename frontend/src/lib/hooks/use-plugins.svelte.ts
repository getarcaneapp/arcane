import { createQueries } from '@tanstack/svelte-query';

import { pluginListQuery } from '#lib/query/plugins.js';
import { environmentStore } from '#lib/stores/environment.store.svelte.js';
import { hasPermission } from '#lib/utils/auth.js';

export type PluginResource = 'project' | 'image' | 'volume' | 'network' | 'container';
export function usePluginHooks(environmentId?: () => string) {
	const environments = $derived.by(() => {
		const selected = environmentId?.();
		const available = selected || !environmentStore.filter.length ? environmentStore.enabled : environmentStore.shown;
		return available.filter(({ id }) => (!selected || id === selected) && hasPermission('plugins:read', id));
	});
	const queries = createQueries(() => ({
		queries: environments.map(({ id }) => ({ ...pluginListQuery(id), retry: false, staleTime: 60000 }))
	}));
	return {
		get pending() {
			return queries.some((query) => query.isPending);
		},
		at<T extends 'app' | 'sidebar' | 'container.tab' | `${PluginResource}.actions` | 'dashboard.widget'>(target: T) {
			const key = `ui.${target}`;
			return queries.flatMap((query, index) => {
				const environment = environments[index];
				if (!environment || query.error) return [];
				return (query.data ?? []).flatMap((plugin) => {
					if (!plugin.enabled || !plugin.available) return [];
					return Object.entries(plugin.hooks ?? {}).flatMap(([name, title]) => {
						const direct = target.endsWith('.actions') && name.startsWith(`${key}.`);
						if (direct) {
							if (!hasPermission('plugins:execute', environment.id)) return [];
						} else if (name !== key || !plugin.frontend) return [];
						return [{ target, title, action: direct ? name.slice(key.length + 1) : undefined, plugin, environment }];
					});
				});
			});
		}
	};
}
