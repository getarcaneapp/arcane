import type { Category } from './category';

export interface SearchResponse {
	query: string;
	results: Category[];
	count: number;
}

export interface ResourceSearchResult {
	type: string;
	id: string;
	name: string;
	detail?: string;
	/** Empty for manager-wide resources such as users or templates. */
	environmentId?: string;
	/** A backup's resource; `targetId` is empty when that resource no longer exists. */
	targetType?: string;
	targetId?: string;
	createdAt?: string;
}

export interface ResourceSearchResponse {
	data: ResourceSearchResult[];
	failedEnvironments?: { environment: { id: string; name: string }; message: string }[];
}
