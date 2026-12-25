import { z } from 'zod/v4';

import { m } from '#lib/paraglide/messages.js';
import type { SettingKey, Settings } from '#lib/types/settings.js';

const httpUrl = z.url({ protocol: /^https?$/ });
// The schemes the backend's LDAP client can dial.
const ldapUrl = z.url({ protocol: /^(ldaps?|ldapi|cldap)$/ });

const authenticationFields = z.object({
	authLocalEnabled: z.boolean(),
	authSessionTimeout: z
		.int({ error: () => m.security_session_timeout_integer() })
		.min(15, { error: () => m.security_session_timeout_min() })
		.max(525600, { error: () => m.security_session_timeout_max() }),
	authPasswordMinLength: z
		.int({ error: () => m.minimum_length_range() })
		.min(8, { error: () => m.minimum_length_range() })
		.max(128, { error: () => m.minimum_length_range() }),
	authPasswordRequireUppercase: z.boolean(),
	authPasswordRequireLowercase: z.boolean(),
	authPasswordRequireNumber: z.boolean(),
	authPasswordRequireSymbol: z.boolean(),
	hstsEnabled: z.boolean(),
	oidcEnabled: z.boolean(),
	oidcMergeAccounts: z.boolean(),
	oidcSkipTlsVerify: z.boolean(),
	oidcAutoRedirectToProvider: z.boolean(),
	oidcClientId: z.string().trim(),
	oidcClientSecret: z.string().trim(),
	oidcClearClientSecret: z.boolean(),
	oidcIssuerUrl: z.string().trim(),
	oidcScopes: z.string().trim(),
	oidcGroupsClaim: z.string().trim(),
	oidcProviderName: z.string().trim(),
	oidcProviderLogoUrl: z.string().trim(),
	ldapEnabled: z.boolean(),
	ldapUrl: z.string().trim(),
	ldapBindDn: z.string().trim(),
	ldapBindPassword: z.string(),
	ldapClearBindPassword: z.boolean(),
	ldapBase: z.string().trim(),
	ldapUserSearchFilter: z.string().trim(),
	ldapUserGroupSearchFilter: z.string().trim(),
	ldapSkipCertVerify: z.boolean(),
	ldapStartTls: z.boolean(),
	ldapAttributeUserUniqueIdentifier: z.string().trim(),
	ldapAttributeUserUsername: z.string().trim(),
	ldapAttributeUserEmail: z.string().trim(),
	ldapAttributeUserDisplayName: z.string().trim(),
	ldapAttributeUserProfilePicture: z.string().trim(),
	ldapAttributeGroupMember: z.string().trim(),
	ldapAttributeGroupName: z.string().trim(),
	ldapSoftDeleteUsers: z.boolean(),
	// A cron expression. The backend checks its syntax and reports errors for this field.
	ldapSyncInterval: z.string().trim(),
	scimEnabled: z.boolean()
});

export type AuthenticationFormValues = z.infer<typeof authenticationFields>;

interface SavedSettings {
	values: () => Settings;
	isLocked: (key: SettingKey) => boolean;
}

export function authenticationFormSchema(saved: SavedSettings) {
	return authenticationFields.superRefine((data, ctx) => {
		const current = saved.values();
		const oidcLocked = saved.isLocked('oidcEnabled');
		const ldapLocked = saved.isLocked('ldapEnabled');
		const addIssue = (field: keyof AuthenticationFormValues, message: string) =>
			ctx.addIssue({ code: 'custom', message, path: [field] });

		const oidcEnabled = oidcLocked ? current.oidcEnabled : data.oidcEnabled;
		const ldapEnabled = ldapLocked ? current.ldapEnabled : data.ldapEnabled;
		if (!oidcEnabled && !ldapEnabled && !data.authLocalEnabled) {
			addIssue('authLocalEnabled', m.security_enable_one_provider());
		}

		if (data.oidcEnabled && !oidcLocked) {
			for (const field of ['oidcClientId', 'oidcIssuerUrl'] as const) {
				if (!data[field]) addIssue(field, m.security_oidc_required_fields());
			}
			const secretKept = !!current.oidcClientSecret && !data.oidcClearClientSecret;
			if (!secretKept && !data.oidcClientSecret) {
				addIssue('oidcClientSecret', m.security_oidc_required_fields());
			}
			if (data.oidcIssuerUrl && !saved.isLocked('oidcIssuerUrl') && !httpUrl.safeParse(data.oidcIssuerUrl).success) {
				addIssue('oidcIssuerUrl', m.oidc_issuer_url_invalid());
			}
		}

		if (data.ldapEnabled && !ldapLocked) {
			for (const field of [
				'ldapUrl',
				'ldapBindDn',
				'ldapBase',
				'ldapAttributeUserUniqueIdentifier',
				'ldapAttributeUserUsername',
				'ldapSyncInterval'
			] as const) {
				if (!data[field]) addIssue(field, m.required_when_ldap_is_enabled());
			}
			const passwordKept = !!current.ldapBindPassword && !data.ldapClearBindPassword;
			if (!passwordKept && !data.ldapBindPassword.trim()) {
				addIssue('ldapBindPassword', m.required_when_ldap_is_enabled());
			}
			if (data.ldapUrl && !saved.isLocked('ldapUrl') && !ldapUrl.safeParse(data.ldapUrl).success) {
				addIssue('ldapUrl', m.ldap_url_invalid());
			}
		}
	});
}
