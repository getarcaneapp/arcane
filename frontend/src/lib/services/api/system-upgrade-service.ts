import type { UpgradeCheckResult, UpgradeJob } from '#lib/types/system.js';
import type { VersionInfo } from '#lib/types/version.js';

import { apiClient, type APIRequestConfig } from '../api-service';

type ApiResponse<T> = {
	success: boolean;
	data: T;
	message?: string;
};

async function checkUpgradeAvailable(
	environmentId: string = '0',
	config?: APIRequestConfig
): Promise<UpgradeCheckResult> {
	const res = await apiClient.get<UpgradeCheckResult>(`/agents/${environmentId}/system/upgrade/check`, config);
	return res.data;
}

async function startUpgradeJob(environmentIds: string[]): Promise<UpgradeJob> {
	const res = await apiClient.post<ApiResponse<UpgradeJob>>(`/agents/${environmentIds.join(',')}/system/upgrade/jobs`);
	return res.data.data;
}

async function getCurrentUpgradeJob(): Promise<UpgradeJob> {
	const res = await apiClient.get<ApiResponse<UpgradeJob>>('/agents/0/system/upgrade/jobs/current', {
		timeout: 5000
	});
	return res.data.data;
}

async function getVersionInfo(environmentId: string = '0', releaseNotes = false): Promise<VersionInfo> {
	if (environmentId === '0') {
		const res = await apiClient.get<VersionInfo>('/app/version', { params: { releaseNotes }, timeout: 5000 });
		return res.data;
	}

	const res = await apiClient.get<ApiResponse<VersionInfo>>(`/agents/${environmentId}/version`, {
		params: { releaseNotes },
		timeout: 5000
	});
	return res.data.data;
}

export default {
	checkUpgradeAvailable,
	startUpgradeJob,
	getCurrentUpgradeJob,
	getVersionInfo
};
