import { z } from 'zod/v4';

import { m } from '#lib/paraglide/messages.js';
import type { NotificationProviderKey, ProviderFormValuesMap } from '#lib/types/ui/notification.js';

// Credentials are never sent back to the browser, so a blank field can still have a saved value behind it.
export interface SavedCredentials {
	credentials: boolean;
	password: boolean;
	token: boolean;
}

const eventFields = {
	eventImageUpdate: z.boolean(),
	eventContainerUpdate: z.boolean(),
	eventVulnerabilityFound: z.boolean(),
	eventPruneReport: z.boolean(),
	eventAutoHeal: z.boolean(),
	eventMetricsAlert: z.boolean(),
	eventRiskAlert: z.boolean(),
	eventContainerOom: z.boolean(),
	eventContainerDied: z.boolean(),
	eventContainerUnhealthy: z.boolean(),
	eventDeploymentSuccessful: z.boolean(),
	eventDeploymentFailed: z.boolean()
};

export const EVENT_KEYS = Object.keys(eventFields) as (keyof typeof eventFields)[];

const portError = { error: () => m.notifications_signal_port_invalid() };
// A cleared number input holds ''. Port 0 means "not set", which most providers read as their default port.
const port = z.union([z.literal('').transform(() => 0), z.int().min(0, portError).max(65535, portError)], portError);

function priority(min: number, max: number) {
	const error = { error: () => m.whole_number_range({ min, max }) };
	return z.int(error).min(min, error).max(max, error);
}

function requirePort(ctx: z.RefinementCtx, field: string, value: number) {
	if (value === 0) ctx.addIssue({ code: 'custom', message: m.notifications_signal_port_invalid(), path: [field] });
}

function requireField(ctx: z.RefinementCtx, field: string, value: string, message: string = m.common_required()) {
	if (!value.trim()) ctx.addIssue({ code: 'custom', message, path: [field] });
}

// Comma-separated lists are sent without their blank entries, so "," is an empty list.
function requireListEntry(ctx: z.RefinementCtx, field: string, value: string, message?: string) {
	requireField(ctx, field, value.replaceAll(',', ''), message);
}

export const providerSchemas = {
	discord: (saved: SavedCredentials) =>
		z
			.object({
				enabled: z.boolean(),
				webhookId: z.string().trim(),
				token: z.string().trim(),
				username: z.string().trim(),
				avatarUrl: z.string().trim(),
				...eventFields
			})
			.superRefine((data, ctx) => {
				if (!data.enabled) return;
				requireField(ctx, 'webhookId', data.webhookId);
				if (!saved.credentials) requireField(ctx, 'token', data.token);
			}),
	email: () =>
		z
			.object({
				enabled: z.boolean(),
				smtpHost: z.string().trim(),
				smtpPort: port,
				smtpUsername: z.string().trim(),
				smtpPassword: z.string(),
				// The backend also takes a display name, as in "Arcane <notifications@example.com>".
				fromAddress: z.string().trim(),
				toAddresses: z.string().trim(),
				tlsMode: z.enum(['none', 'starttls', 'ssl']),
				authMode: z.enum(['none', 'auto', 'plain', 'login', 'crammd5']),
				subjectTemplate: z.string(),
				bodyTemplate: z.string(),
				...eventFields
			})
			.superRefine((data, ctx) => {
				if (!data.enabled) return;
				requireField(ctx, 'smtpHost', data.smtpHost);
				requirePort(ctx, 'smtpPort', data.smtpPort);
				requireField(ctx, 'fromAddress', data.fromAddress);
				requireListEntry(ctx, 'toAddresses', data.toAddresses);
			}),
	telegram: (saved: SavedCredentials) =>
		z
			.object({
				enabled: z.boolean(),
				botToken: z.string().trim(),
				destinations: z.array(z.object({ chatId: z.string().trim(), topicId: z.string().trim() })),
				preview: z.boolean(),
				notification: z.boolean(),
				title: z.string().trim(),
				...eventFields
			})
			.superRefine((data, ctx) => {
				if (!data.enabled) return;
				if (!saved.credentials) requireField(ctx, 'botToken', data.botToken);
				if (!data.destinations.some((row) => row.chatId || row.topicId)) {
					ctx.addIssue({ code: 'custom', message: m.common_required(), path: ['destinations'] });
				}
				for (const [index, { chatId, topicId }] of data.destinations.entries()) {
					const addIssue = (field: 'chatId' | 'topicId', message: string) =>
						ctx.addIssue({ code: 'custom', message, path: ['destinations', index, field] });
					if (topicId && !chatId) addIssue('chatId', m.common_required());
					if (chatId.includes(':')) addIssue('chatId', m.notifications_telegram_chat_id_invalid());
					if (topicId && !/^[1-9]\d*$/.test(topicId)) addIssue('topicId', m.telegram_topic_id_invalid());
				}
			}),
	signal: (saved: SavedCredentials) =>
		z
			.object({
				enabled: z.boolean(),
				host: z.string().trim(),
				port,
				user: z.string().trim(),
				password: z.string(),
				token: z.string().trim(),
				source: z.string().trim(),
				recipients: z.string().trim(),
				disableTls: z.boolean(),
				notifySelf: z.boolean(),
				...eventFields
			})
			.superRefine((data, ctx) => {
				if (!data.enabled) return;
				requireField(ctx, 'host', data.host, m.notifications_signal_host_required());
				requirePort(ctx, 'port', data.port);
				requireField(ctx, 'source', data.source, m.notifications_signal_source_required());
				if (data.source && !data.source.startsWith('+')) {
					ctx.addIssue({ code: 'custom', message: m.notifications_signal_source_format(), path: ['source'] });
				}
				requireListEntry(ctx, 'recipients', data.recipients, m.notifications_signal_recipients_required());

				const hasPassword = Boolean(data.password.trim()) || saved.password;
				const wantsBasicAuth = Boolean(data.user || data.password.trim());
				const hasBasicAuth = Boolean(data.user) && hasPassword;
				const hasTokenAuth = Boolean(data.token) || (!wantsBasicAuth && saved.token);
				if (data.user && !hasPassword) {
					ctx.addIssue({ code: 'custom', message: m.notifications_signal_auth_required(), path: ['password'] });
				}
				if (!hasBasicAuth && !hasTokenAuth) {
					ctx.addIssue({ code: 'custom', message: m.notifications_signal_auth_required(), path: ['user'] });
				}
				if (hasBasicAuth && hasTokenAuth) {
					ctx.addIssue({ code: 'custom', message: m.notifications_signal_auth_conflict(), path: ['token'] });
				}
			}),
	slack: (saved: SavedCredentials) =>
		z
			.object({
				enabled: z.boolean(),
				token: z.string().trim(),
				botName: z.string().trim(),
				icon: z.string().trim(),
				color: z.string().trim(),
				title: z.string().trim(),
				channel: z.string().trim(),
				threadTs: z.string().trim(),
				...eventFields
			})
			.superRefine((data, ctx) => {
				if (!data.enabled || saved.credentials) return;
				requireField(ctx, 'token', data.token, m.notifications_slack_token_required());
			}),
	ntfy: () =>
		z
			.object({
				enabled: z.boolean(),
				host: z.string().trim(),
				port,
				topic: z.string().trim(),
				username: z.string().trim(),
				password: z.string(),
				clearPassword: z.boolean(),
				title: z.string().trim(),
				priority: z.string(),
				autoPriority: z.boolean(),
				tags: z.string().trim(),
				icon: z.string().trim(),
				cache: z.boolean(),
				firebase: z.boolean(),
				disableTls: z.boolean(),
				disableTlsVerification: z.boolean(),
				...eventFields
			})
			.superRefine((data, ctx) => {
				if (data.enabled) requireField(ctx, 'topic', data.topic);
			}),
	pushover: (saved: SavedCredentials) =>
		z
			.object({
				enabled: z.boolean(),
				token: z.string().trim(),
				user: z.string().trim(),
				devices: z.string().trim(),
				priority: priority(-2, 2),
				autoPriority: z.boolean(),
				title: z.string().trim(),
				...eventFields
			})
			.superRefine((data, ctx) => {
				if (!data.enabled) return;
				if (!saved.credentials) requireField(ctx, 'token', data.token);
				requireField(ctx, 'user', data.user);
			}),
	gotify: (saved: SavedCredentials) =>
		z
			.object({
				enabled: z.boolean(),
				host: z.string().trim(),
				port,
				token: z.string().trim(),
				path: z.string().trim(),
				priority: priority(-2, 10),
				autoPriority: z.boolean(),
				title: z.string().trim(),
				disableTls: z.boolean(),
				insecureSkipVerify: z.boolean(),
				useHeader: z.boolean(),
				...eventFields
			})
			.superRefine((data, ctx) => {
				if (!data.enabled) return;
				requireField(ctx, 'host', data.host);
				if (!saved.credentials) requireField(ctx, 'token', data.token);
			}),
	matrix: (saved: SavedCredentials) =>
		z
			.object({
				enabled: z.boolean(),
				host: z.string().trim(),
				port,
				rooms: z.string().trim(),
				username: z.string().trim(),
				password: z.string(),
				disableTlsVerification: z.boolean(),
				insecureSkipVerify: z.boolean(),
				...eventFields
			})
			.superRefine((data, ctx) => {
				if (!data.enabled) return;
				requireField(ctx, 'host', data.host);
				if (!saved.credentials) requireField(ctx, 'password', data.password);
			}),
	// The backend adds https:// to webhook URLs without a scheme, so a bare host is valid here.
	googlechat: () =>
		z
			.object({
				enabled: z.boolean(),
				webhookUrl: z.string().trim(),
				...eventFields
			})
			.superRefine((data, ctx) => {
				if (data.enabled) requireField(ctx, 'webhookUrl', data.webhookUrl);
			}),
	generic: () =>
		z
			.object({
				enabled: z.boolean(),
				webhookUrl: z.string().trim(),
				method: z.string().trim(),
				contentType: z.string().trim(),
				titleKey: z.string().trim(),
				messageKey: z.string().trim(),
				customHeaders: z.string().trim(),
				payloadTemplate: z.string(),
				successBodyContains: z.string(),
				...eventFields
			})
			.superRefine((data, ctx) => {
				if (data.enabled) requireField(ctx, 'webhookUrl', data.webhookUrl);
			})
} satisfies {
	[K in NotificationProviderKey]: (saved: SavedCredentials) => z.ZodType<ProviderFormValuesMap[K]>;
};
