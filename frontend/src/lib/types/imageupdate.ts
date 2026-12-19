export interface ImageUpdateCheck {
	checkTime: string;
	updateType: string;
	currentVersion: string;
	currentCreated?: string;
	latestCreated?: string;
	authMethod?: 'none' | 'anonymous' | 'credential' | 'unknown';
	authUsername?: string;
	authRegistry?: string;
	responseTimeMs: number;
	hasUpdate: boolean;
	usedCredential?: boolean;
	blocked?: boolean;
	blockedReason?: string;
}

export interface ImageUpdateResponse extends ImageUpdateCheck {
	imageUpdate?: ImageUpdateResponse;
	containerUpdates?: Record<string, ImageUpdateResponse>;
	activityId?: string;
	latestVersion?: string;
	currentDigest?: string;
	latestDigest?: string;
	error?: string;
}
