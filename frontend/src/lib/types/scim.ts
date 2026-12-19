import type { ApiKey } from './apikey';

export type ScimConfig = {
	baseUrl: string;
	token?: ApiKey;
};
