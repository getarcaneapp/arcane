import type { EmailTemplate, NotificationSettings } from '../notification';
import type { CreateRequest } from './pagination';

export type EmailTLSMode = 'none' | 'starttls' | 'ssl';
export type EmailAuthMode = 'none' | 'auto' | 'plain' | 'login' | 'crammd5';

export type NotificationSettingsWritable = 'provider' | 'enabled' | 'config';

export type NotificationSettingsUpsert = CreateRequest<
	NotificationSettings,
	NotificationSettingsWritable,
	NotificationSettingsWritable
>;

export const NOTIFICATION_PROVIDER_KEYS = [
	'email',
	'discord',
	'telegram',
	'signal',
	'slack',
	'ntfy',
	'pushover',
	'gotify',
	'matrix',
	'googlechat',
	'generic'
] as const;
export type NotificationProviderKey = (typeof NOTIFICATION_PROVIDER_KEYS)[number];

export interface BaseProviderFormValues {
	enabled: boolean;
	eventImageUpdate: boolean;
	eventContainerUpdate: boolean;
	eventVulnerabilityFound: boolean;
	eventPruneReport: boolean;
	eventAutoHeal: boolean;
	eventMetricsAlert: boolean;
	eventContainerOom: boolean;
	eventContainerDied: boolean;
	eventContainerUnhealthy: boolean;
	eventDeploymentSuccessful: boolean;
	eventDeploymentFailed: boolean;
}

export interface DiscordFormValues extends BaseProviderFormValues {
	webhookId: string;
	token: string;
	username: string;
	avatarUrl: string;
}

export interface EmailFormValues extends BaseProviderFormValues, EmailTemplate {
	smtpHost: string;
	smtpPort: number;
	smtpUsername: string;
	smtpPassword: string;
	fromAddress: string;
	toAddresses: string;
	tlsMode: EmailTLSMode;
	authMode: EmailAuthMode;
}

export interface TelegramDestination {
	chatId: string;
	topicId: string;
}

export interface TelegramFormValues extends BaseProviderFormValues {
	botToken: string;
	destinations: TelegramDestination[];
	preview: boolean;
	notification: boolean;
	title: string;
}

export interface SignalFormValues extends BaseProviderFormValues {
	host: string;
	port: number;
	user: string;
	password: string;
	token: string;
	source: string;
	recipients: string;
	disableTls: boolean;
	notifySelf: boolean;
}

export interface SlackFormValues extends BaseProviderFormValues {
	token: string;
	botName: string;
	icon: string;
	color: string;
	title: string;
	channel: string;
	threadTs: string;
}

export interface NtfyFormValues extends BaseProviderFormValues {
	host: string;
	port: number;
	topic: string;
	username: string;
	password: string;
	clearPassword: boolean;
	title: string;
	priority: string;
	autoPriority: boolean;
	tags: string;
	icon: string;
	cache: boolean;
	firebase: boolean;
	disableTls: boolean;
	disableTlsVerification: boolean;
}

export interface PushoverFormValues extends BaseProviderFormValues {
	token: string;
	user: string;
	devices: string;
	priority: number;
	autoPriority: boolean;
	title: string;
}

export interface GotifyFormValues extends BaseProviderFormValues {
	host: string;
	port: number;
	token: string;
	path: string;
	priority: number;
	autoPriority: boolean;
	title: string;
	disableTls: boolean;
	insecureSkipVerify: boolean;
	useHeader: boolean;
}

export interface GoogleChatFormValues extends BaseProviderFormValues {
	webhookUrl: string;
}

export interface MatrixFormValues extends BaseProviderFormValues {
	host: string;
	port: number;
	rooms: string;
	username: string;
	password: string;
	disableTlsVerification: boolean;
	insecureSkipVerify: boolean;
}

export interface GenericFormValues extends BaseProviderFormValues {
	webhookUrl: string;
	method: string;
	contentType: string;
	titleKey: string;
	messageKey: string;
	customHeaders: string;
	payloadTemplate: string;
	successBodyContains: string;
}

export type ProviderFormValuesMap = {
	discord: DiscordFormValues;
	email: EmailFormValues;
	telegram: TelegramFormValues;
	signal: SignalFormValues;
	slack: SlackFormValues;
	ntfy: NtfyFormValues;
	pushover: PushoverFormValues;
	gotify: GotifyFormValues;
	matrix: MatrixFormValues;
	googlechat: GoogleChatFormValues;
	generic: GenericFormValues;
};

type ProviderConfig = Record<string, unknown>;
type ProviderEvents = Partial<
	Record<
		| 'image_update'
		| 'container_update'
		| 'vulnerability_found'
		| 'prune_report'
		| 'auto_heal'
		| 'metrics_alert'
		| 'container_oom'
		| 'container_died'
		| 'container_unhealthy'
		| 'deployment_successful'
		| 'deployment_failed',
		boolean
	>
>;

function getConfig(settings?: NotificationSettings): ProviderConfig {
	return (settings?.config ?? {}) as ProviderConfig;
}

function getEvents(config: ProviderConfig): ProviderEvents {
	return (config['events'] ?? {}) as ProviderEvents;
}

function getString(config: ProviderConfig, key: string, fallback = ''): string {
	return typeof config[key] === 'string' ? (config[key] as string) : fallback;
}

function getNumber(config: ProviderConfig, key: string, fallback = 0): number {
	return typeof config[key] === 'number' ? (config[key] as number) : fallback;
}

function getBoolean(config: ProviderConfig, key: string, fallback = false): boolean {
	return typeof config[key] === 'boolean' ? (config[key] as boolean) : fallback;
}

function getStringArray(config: ProviderConfig, key: string): string[] {
	const value = config[key];
	if (!Array.isArray(value)) return [];
	return value.filter((item): item is string => typeof item === 'string');
}

function getStringRecord(config: ProviderConfig, key: string): Record<string, string> {
	const value = config[key];
	if (!value || typeof value !== 'object' || Array.isArray(value)) return {};
	return Object.fromEntries(
		Object.entries(value as Record<string, unknown>).filter(([, entryValue]) => typeof entryValue === 'string') as Array<
			[string, string]
		>
	);
}

function eventFlagsToFormValues(
	events: ProviderEvents
): Pick<
	BaseProviderFormValues,
	| 'eventImageUpdate'
	| 'eventContainerUpdate'
	| 'eventVulnerabilityFound'
	| 'eventPruneReport'
	| 'eventAutoHeal'
	| 'eventMetricsAlert'
	| 'eventContainerOom'
	| 'eventContainerDied'
	| 'eventContainerUnhealthy'
	| 'eventDeploymentSuccessful'
	| 'eventDeploymentFailed'
> {
	return {
		eventImageUpdate: events['image_update'] ?? true,
		eventContainerUpdate: events['container_update'] ?? true,
		eventVulnerabilityFound: events['vulnerability_found'] ?? true,
		eventPruneReport: events['prune_report'] ?? true,
		eventAutoHeal: events['auto_heal'] ?? true,
		eventMetricsAlert: events['metrics_alert'] ?? true,
		eventContainerOom: events['container_oom'] ?? true,
		eventContainerDied: events['container_died'] ?? true,
		eventContainerUnhealthy: events['container_unhealthy'] ?? true,
		eventDeploymentSuccessful: events['deployment_successful'] ?? false,
		eventDeploymentFailed: events['deployment_failed'] ?? false
	};
}

function formValuesToEventFlags(values: BaseProviderFormValues): ProviderEvents {
	return {
		image_update: values.eventImageUpdate,
		container_update: values.eventContainerUpdate,
		vulnerability_found: values.eventVulnerabilityFound,
		prune_report: values.eventPruneReport,
		auto_heal: values.eventAutoHeal,
		metrics_alert: values.eventMetricsAlert,
		container_oom: values.eventContainerOom,
		container_died: values.eventContainerDied,
		container_unhealthy: values.eventContainerUnhealthy,
		deployment_successful: values.eventDeploymentSuccessful,
		deployment_failed: values.eventDeploymentFailed
	};
}

export function discordSettingsToFormValues(settings?: NotificationSettings): DiscordFormValues {
	const cfg = getConfig(settings);
	const events = getEvents(cfg);
	return {
		enabled: settings?.enabled ?? false,
		webhookId: getString(cfg, 'webhookId'),
		token: getString(cfg, 'token'),
		username: getString(cfg, 'username', 'Arcane'),
		avatarUrl: getString(cfg, 'avatarUrl'),
		...eventFlagsToFormValues(events)
	};
}

export function emailSettingsToFormValues(settings?: NotificationSettings): EmailFormValues {
	const cfg = getConfig(settings);
	const events = getEvents(cfg);
	return {
		enabled: settings?.enabled ?? false,
		smtpHost: getString(cfg, 'smtpHost'),
		smtpPort: getNumber(cfg, 'smtpPort', 587),
		smtpUsername: getString(cfg, 'smtpUsername'),
		smtpPassword: getString(cfg, 'smtpPassword'),
		fromAddress: getString(cfg, 'fromAddress'),
		toAddresses: getStringArray(cfg, 'toAddresses').join(', '),
		tlsMode: getString(cfg, 'tlsMode', 'starttls') as EmailTLSMode,
		authMode: getString(cfg, 'authMode', 'auto') as EmailAuthMode,
		subjectTemplate: getString(cfg, 'subjectTemplate'),
		bodyTemplate: getString(cfg, 'bodyTemplate'),
		...eventFlagsToFormValues(events)
	};
}

function telegramChatIdsToDestinations(chatIds: string[]): TelegramDestination[] {
	const destinations = chatIds.map((entry) => {
		const separator = entry.indexOf(':');
		if (separator < 0) return { chatId: entry.trim(), topicId: '' };
		return { chatId: entry.slice(0, separator).trim(), topicId: entry.slice(separator + 1).trim() };
	});
	return destinations.length > 0 ? destinations : [{ chatId: '', topicId: '' }];
}

function telegramDestinationsToChatIds(destinations: TelegramDestination[]): string[] {
	return destinations
		.map(({ chatId, topicId }) => ({ chatId: chatId.trim(), topicId: topicId.trim() }))
		.filter(({ chatId, topicId }) => chatId.length > 0 || topicId.length > 0)
		.map(({ chatId, topicId }) => (topicId ? `${chatId}:${topicId}` : chatId));
}

export function telegramSettingsToFormValues(settings?: NotificationSettings): TelegramFormValues {
	const cfg = getConfig(settings);
	const events = getEvents(cfg);
	return {
		enabled: settings?.enabled ?? false,
		botToken: getString(cfg, 'botToken'),
		destinations: telegramChatIdsToDestinations(getStringArray(cfg, 'chatIds')),
		preview: getBoolean(cfg, 'preview', true),
		notification: getBoolean(cfg, 'notification', true),
		title: getString(cfg, 'title'),
		...eventFlagsToFormValues(events)
	};
}

export function signalSettingsToFormValues(settings?: NotificationSettings): SignalFormValues {
	const cfg = getConfig(settings);
	const events = getEvents(cfg);
	return {
		enabled: settings?.enabled ?? false,
		host: getString(cfg, 'host', 'localhost'),
		port: getNumber(cfg, 'port', 8080),
		user: getString(cfg, 'user'),
		password: getString(cfg, 'password'),
		token: getString(cfg, 'token'),
		source: getString(cfg, 'source'),
		recipients: getStringArray(cfg, 'recipients').join(', '),
		disableTls: getBoolean(cfg, 'disableTls', false),
		notifySelf: getBoolean(cfg, 'notifySelf', true),
		...eventFlagsToFormValues(events)
	};
}

export function slackSettingsToFormValues(settings?: NotificationSettings): SlackFormValues {
	const cfg = getConfig(settings);
	const events = getEvents(cfg);
	return {
		enabled: settings?.enabled ?? false,
		token: getString(cfg, 'token'),
		botName: getString(cfg, 'botName', 'Arcane'),
		icon: getString(cfg, 'icon'),
		color: getString(cfg, 'color'),
		title: getString(cfg, 'title'),
		channel: getString(cfg, 'channel'),
		threadTs: getString(cfg, 'threadTs'),
		...eventFlagsToFormValues(events)
	};
}

export function discordFormValuesToSettings(values: DiscordFormValues): NotificationSettingsUpsert {
	return {
		provider: 'discord',
		enabled: values.enabled,
		config: {
			webhookId: values.webhookId,
			token: values.token,
			username: values.username,
			avatarUrl: values.avatarUrl,
			events: formValuesToEventFlags(values)
		}
	};
}

export function emailFormValuesToSettings(values: EmailFormValues): NotificationSettingsUpsert {
	return {
		provider: 'email',
		enabled: values.enabled,
		config: {
			smtpHost: values.smtpHost,
			smtpPort: values.smtpPort,
			smtpUsername: values.smtpUsername,
			smtpPassword: values.smtpPassword,
			fromAddress: values.fromAddress,
			toAddresses: values.toAddresses
				.split(',')
				.map((addr) => addr.trim())
				.filter((addr) => addr.length > 0),
			tlsMode: values.tlsMode,
			authMode: values.authMode,
			subjectTemplate: values.subjectTemplate.trim(),
			bodyTemplate: values.bodyTemplate.trim(),
			events: formValuesToEventFlags(values)
		}
	};
}

export function telegramFormValuesToSettings(values: TelegramFormValues): NotificationSettingsUpsert {
	return {
		provider: 'telegram',
		enabled: values.enabled,
		config: {
			botToken: values.botToken,
			chatIds: telegramDestinationsToChatIds(values.destinations),
			preview: values.preview,
			notification: values.notification,
			title: values.title,
			events: formValuesToEventFlags(values)
		}
	};
}

export function signalFormValuesToSettings(values: SignalFormValues): NotificationSettingsUpsert {
	return {
		provider: 'signal',
		enabled: values.enabled,
		config: {
			host: values.host,
			port: values.port,
			user: values.user,
			password: values.password,
			token: values.token,
			source: values.source,
			recipients: values.recipients
				.split(',')
				.map((recipient) => recipient.trim())
				.filter((recipient) => recipient.length > 0),
			disableTls: values.disableTls,
			notifySelf: values.notifySelf,
			events: formValuesToEventFlags(values)
		}
	};
}

export function slackFormValuesToSettings(values: SlackFormValues): NotificationSettingsUpsert {
	return {
		provider: 'slack',
		enabled: values.enabled,
		config: {
			token: values.token,
			botName: values.botName,
			icon: values.icon,
			color: values.color,
			title: values.title,
			channel: values.channel,
			threadTs: values.threadTs,
			events: formValuesToEventFlags(values)
		}
	};
}

export function ntfySettingsToFormValues(settings?: NotificationSettings): NtfyFormValues {
	const cfg = getConfig(settings);
	const events = getEvents(cfg);
	return {
		enabled: settings?.enabled ?? false,
		host: getString(cfg, 'host', 'ntfy.sh'),
		port: getNumber(cfg, 'port', 0),
		topic: getString(cfg, 'topic'),
		username: getString(cfg, 'username'),
		password: getString(cfg, 'password'),
		clearPassword: false,
		title: getString(cfg, 'title'),
		priority: getString(cfg, 'priority', 'default'),
		autoPriority: getBoolean(cfg, 'autoPriority'),
		tags: getStringArray(cfg, 'tags').join(', '),
		icon: getString(cfg, 'icon'),
		cache: getBoolean(cfg, 'cache', true),
		firebase: getBoolean(cfg, 'firebase', true),
		disableTls: getBoolean(cfg, 'disableTls', false),
		disableTlsVerification: getBoolean(cfg, 'disableTlsVerification', false),
		...eventFlagsToFormValues(events)
	};
}

export function pushoverSettingsToFormValues(settings?: NotificationSettings): PushoverFormValues {
	const cfg = getConfig(settings);
	const events = getEvents(cfg);
	return {
		enabled: settings?.enabled ?? false,
		token: getString(cfg, 'token'),
		user: getString(cfg, 'user'),
		devices: getStringArray(cfg, 'devices').join(', '),
		priority: Number(cfg['priority'] ?? 0),
		autoPriority: getBoolean(cfg, 'autoPriority'),
		title: getString(cfg, 'title'),
		...eventFlagsToFormValues(events)
	};
}

export function gotifySettingsToFormValues(settings?: NotificationSettings): GotifyFormValues {
	const cfg = getConfig(settings);
	const events = getEvents(cfg);
	return {
		enabled: settings?.enabled ?? false,
		host: getString(cfg, 'host'),
		port: getNumber(cfg, 'port', 0),
		token: getString(cfg, 'token'),
		path: getString(cfg, 'path'),
		priority: Number(cfg['priority'] ?? 0),
		autoPriority: getBoolean(cfg, 'autoPriority'),
		title: getString(cfg, 'title'),
		disableTls: getBoolean(cfg, 'disableTls', false),
		insecureSkipVerify: getBoolean(cfg, 'insecureSkipVerify', false),
		useHeader: getBoolean(cfg, 'useHeader', false),
		...eventFlagsToFormValues(events)
	};
}

export function matrixSettingsToFormValues(settings?: NotificationSettings): MatrixFormValues {
	const cfg = getConfig(settings);
	const events = getEvents(cfg);
	return {
		enabled: settings?.enabled ?? false,
		host: getString(cfg, 'host'),
		port: getNumber(cfg, 'port', 0),
		rooms: getString(cfg, 'rooms'),
		username: getString(cfg, 'username'),
		password: getString(cfg, 'password'),
		disableTlsVerification: getBoolean(cfg, 'disableTlsVerification', false),
		insecureSkipVerify: getBoolean(cfg, 'insecureSkipVerify', false),
		...eventFlagsToFormValues(events)
	};
}

export function googleChatSettingsToFormValues(settings?: NotificationSettings): GoogleChatFormValues {
	const cfg = getConfig(settings);
	const events = getEvents(cfg);
	return {
		enabled: settings?.enabled ?? false,
		webhookUrl: getString(cfg, 'webhookUrl'),
		...eventFlagsToFormValues(events)
	};
}

export function genericSettingsToFormValues(settings?: NotificationSettings): GenericFormValues {
	const cfg = getConfig(settings);
	const events = getEvents(cfg);
	const customHeaders = getStringRecord(cfg, 'customHeaders');

	const customHeadersStr = Object.entries(customHeaders)
		.map(([key, value]) => `${key}:${value}`)
		.join(', ');

	return {
		enabled: settings?.enabled ?? false,
		webhookUrl: getString(cfg, 'webhookUrl'),
		method: getString(cfg, 'method', 'POST'),
		contentType: getString(cfg, 'contentType', 'application/json'),
		titleKey: getString(cfg, 'titleKey', 'title'),
		messageKey: getString(cfg, 'messageKey', 'message'),
		customHeaders: customHeadersStr,
		payloadTemplate: getString(cfg, 'payloadTemplate'),
		successBodyContains: getString(cfg, 'successBodyContains'),
		...eventFlagsToFormValues(events)
	};
}

export function ntfyFormValuesToSettings(values: NtfyFormValues): NotificationSettingsUpsert {
	return {
		provider: 'ntfy',
		enabled: values.enabled,
		config: {
			host: values.host,
			port: values.port,
			topic: values.topic,
			username: values.username,
			password: values.clearPassword ? null : values.password,
			title: values.title,
			priority: values.priority,
			autoPriority: values.autoPriority,
			tags: values.tags
				.split(',')
				.map((tag) => tag.trim())
				.filter((tag) => tag.length > 0),
			icon: values.icon,
			cache: values.cache,
			firebase: values.firebase,
			disableTls: values.disableTls,
			disableTlsVerification: values.disableTlsVerification,
			events: formValuesToEventFlags(values)
		}
	};
}

export function pushoverFormValuesToSettings(values: PushoverFormValues): NotificationSettingsUpsert {
	return {
		provider: 'pushover',
		enabled: values.enabled,
		config: {
			token: values.token,
			user: values.user,
			devices: values.devices
				.split(',')
				.map((device) => device.trim())
				.filter((device) => device.length > 0),
			priority: values.priority,
			autoPriority: values.autoPriority,
			title: values.title,
			events: formValuesToEventFlags(values)
		}
	};
}

export function gotifyFormValuesToSettings(values: GotifyFormValues): NotificationSettingsUpsert {
	return {
		provider: 'gotify',
		enabled: values.enabled,
		config: {
			host: values.host,
			port: values.port,
			token: values.token,
			path: values.path,
			priority: values.priority,
			autoPriority: values.autoPriority,
			title: values.title,
			disableTls: values.disableTls,
			insecureSkipVerify: values.insecureSkipVerify,
			useHeader: values.useHeader,
			events: formValuesToEventFlags(values)
		}
	};
}

export function matrixFormValuesToSettings(values: MatrixFormValues): NotificationSettingsUpsert {
	return {
		provider: 'matrix',
		enabled: values.enabled,
		config: {
			host: values.host,
			port: values.port,
			rooms: values.rooms,
			username: values.username,
			password: values.password,
			disableTlsVerification: values.disableTlsVerification,
			insecureSkipVerify: values.insecureSkipVerify,
			events: formValuesToEventFlags(values)
		}
	};
}

export function googleChatFormValuesToSettings(values: GoogleChatFormValues): NotificationSettingsUpsert {
	return {
		provider: 'googlechat',
		enabled: values.enabled,
		config: {
			webhookUrl: values.webhookUrl,
			events: formValuesToEventFlags(values)
		}
	};
}

export function genericFormValuesToSettings(values: GenericFormValues): NotificationSettingsUpsert {
	const customHeaders: Record<string, string> = {};
	if (values.customHeaders) {
		const headerPairs = values.customHeaders
			.split(',')
			.map((h) => h.trim())
			.filter((h) => h.length > 0);
		for (const pair of headerPairs) {
			const [key, ...valueParts] = pair.split(':');
			if (key && valueParts.length > 0) {
				customHeaders[key.trim()] = valueParts.join(':').trim();
			}
		}
	}

	return {
		provider: 'generic',
		enabled: values.enabled,
		config: {
			webhookUrl: values.webhookUrl,
			method: values.method,
			contentType: values.contentType,
			titleKey: values.titleKey,
			messageKey: values.messageKey,
			customHeaders: customHeaders,
			payloadTemplate: values.payloadTemplate,
			successBodyContains: values.successBodyContains,
			events: formValuesToEventFlags(values)
		}
	};
}
