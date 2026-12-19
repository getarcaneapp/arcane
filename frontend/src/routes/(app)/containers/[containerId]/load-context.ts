import type { QueryClient } from '@tanstack/svelte-query';

import { resolveDetailEnvironmentId } from '#lib/utils/environments.js';

interface ContainerLoadEvent {
	params: { containerId: string };
	parent: () => Promise<{ queryClient: QueryClient }>;
	url: URL;
}

export async function containerLoadContext({ params, parent, url }: ContainerLoadEvent) {
	const { queryClient } = await parent();
	const envId = await resolveDetailEnvironmentId(url);
	return { queryClient, envId, containerId: params.containerId };
}
