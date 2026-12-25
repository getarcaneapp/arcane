import { createQuery } from '@tanstack/svelte-query';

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
	const query = createQuery(() => ({ ...pluginListQuery(environments), retry: false, staleTime: 60000 }));
	return {
		get pending() {
			return query.isPending;
		},
		at<T extends 'app' | 'sidebar' | 'container.tab' | `${PluginResource}.actions` | 'dashboard.widget'>(target: T) {
			const key = `ui.${target}`;
			if (query.error) return [];
			const entries = (query.data?.byEnvironment ?? []).flatMap(({ environment, data }) =>
				data.flatMap((plugin) => {
					if (!plugin.enabled || !plugin.available) return [];
					return Object.entries(plugin.hooks ?? {}).flatMap(([name, title]) => {
						const direct = target.endsWith('.actions') && name.startsWith(`${key}.`);
						if (direct) {
							if (!hasPermission('plugins:execute', environment.id)) return [];
						} else if (name !== key || !plugin.frontend) return [];
						return [{ target, title, action: direct ? name.slice(key.length + 1) : undefined, plugin, environment }];
					});
				})
			);
			return [...Map.groupBy(entries, ({ plugin, action }) => JSON.stringify([plugin.id, action])).values()].map(
				(copies) => {
					const { environment: _, ...entry } = copies[0]!;
					return {
						...entry,
						environments: copies.map(({ environment, plugin }) => ({ ...environment, form: plugin.form }))
					};
				}
			);
		}
	};
}
