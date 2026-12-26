export type PatchMode = 'update-all' | 'report';

export type PatchStatus = 'patching' | 'completed' | 'failed';

export interface PatchOptions {
	suffix?: string;
	patchedTag?: string;
	scanId?: string;
	timeoutSeconds?: number;
	ignoreErrors?: boolean;
}

export interface PatchScanSummary {
	scanTime: string;
	status: 'pending' | 'scanning' | 'completed' | 'failed';
	fixableCount: number;
	totalCount: number;
}

export interface PatchTarget {
	scanTime: string;
	lastPatch?: PatchRecord;
	lastPatchScan?: PatchScanSummary;
	imageId: string;
	imageRef: string;
	fixableCount: number;
	totalCount: number;
	localOnly?: boolean;
	patchRemoved?: boolean;
}

export type PatchDecision = 'approve' | 'reject' | 'rollback';

export interface PatchDeployment {
	id: string;
	patchId: string;
	workload: string;
	sourceRef: string;
	previousRef: string;
	previousImageId: string;
	rollbackRef?: string;
	patchedRef: string;
	patchedImageId: string;
	status: 'pending' | 'deployed' | 'rolled_back' | 'rejected' | 'failed';
	error?: string;
}

export interface PatchRecord {
	createdAt: string;
	packagesUpdated?: number;
	error?: string;
	activityId?: string;
	durationMs?: number;
	updatedAt?: string;
	id: string;
	environmentId: string;
	originalImageId: string;
	originalRef: string;
	originalDigest?: string;
	patchedRef: string;
	patchedImageId?: string;
	mode: PatchMode;
	status: PatchStatus;
}
