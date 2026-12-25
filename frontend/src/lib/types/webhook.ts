export type WebhookTargetType = 'container' | 'project' | 'updater' | 'gitops' | 'provider';
export type WebhookActionType =
	| 'update'
	| 'start'
	| 'stop'
	| 'restart'
	| 'redeploy'
	| 'up'
	| 'down'
	| 'run'
	| 'sync'
	| 'refresh';

export type WebhookTargetMode = 'selected' | 'all' | 'repository';

export type WebhookTarget = {
	targetId: string;
	targetMode?: WebhookTargetMode;
	resourceIds?: string[];
	repositoryId?: string;
	branch?: string;
	changedFilesOnly?: boolean;
	skipDisabled?: boolean;
};

export type Webhook = WebhookTarget & {
	id: string;
	name: string;
	tokenPrefix: string;
	targetType: WebhookTargetType;
	actionType: WebhookActionType;
	targetName?: string;
	environmentId?: string;
	environmentName?: string;
	enabled: boolean;
	lastTriggeredAt?: string;
	createdAt: string;
};

export type WebhookCreated = WebhookTarget & {
	id: string;
	name: string;
	token: string;
	targetType: WebhookTargetType;
	actionType: WebhookActionType;
	createdAt: string;
};
