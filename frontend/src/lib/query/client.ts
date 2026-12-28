import { QueryClient } from '@tanstack/svelte-query';

import { APIError } from '#lib/services/api-service.js';

export const DEFAULT_CACHE_MINUTES = 10;

export const queryClient = new QueryClient({
	defaultOptions: {
		queries: {
			staleTime: 15_000,
			gcTime: DEFAULT_CACHE_MINUTES * 60_000,
			refetchOnMount: true,
			refetchOnWindowFocus: true,
			refetchOnReconnect: 'always',
			retry: (failureCount, error) => {
				const status = error instanceof APIError ? (error.status ?? 0) : 0;
				return (status < 400 || status >= 500) && failureCount < 2;
			}
		}
	}
});
