import { z } from 'zod/v4';

import { m } from '#lib/paraglide/messages.js';
import { getLocale } from '#lib/paraglide/runtime.js';
import settingsStore from '#lib/stores/config-store.svelte.js';

export interface PasswordPolicy {
	minLength: number;
	requireUppercase: boolean;
	requireLowercase: boolean;
	requireNumber: boolean;
	requireSymbol: boolean;
}

export function parsePasswordPolicyProblem(data: unknown): PasswordPolicy | null {
	if (!data || typeof data !== 'object') return null;
	const record = data as Record<string, unknown>;
	if (record['type'] !== 'urn:arcane:problem:password-policy') return null;
	const details = record['details'];
	if (!details || typeof details !== 'object') return null;
	const policy = (details as Record<string, unknown>)['policy'];
	if (!policy || typeof policy !== 'object') return null;
	const candidate = policy as Record<string, unknown>;
	if (
		typeof candidate['minLength'] !== 'number' ||
		typeof candidate['requireUppercase'] !== 'boolean' ||
		typeof candidate['requireLowercase'] !== 'boolean' ||
		typeof candidate['requireNumber'] !== 'boolean' ||
		typeof candidate['requireSymbol'] !== 'boolean'
	) {
		return null;
	}
	return {
		minLength: candidate['minLength'],
		requireUppercase: candidate['requireUppercase'],
		requireLowercase: candidate['requireLowercase'],
		requireNumber: candidate['requireNumber'],
		requireSymbol: candidate['requireSymbol']
	};
}

/** The policy from settings, or null when this session was not sent one, as during a forced password change. */
function configuredPolicy(): PasswordPolicy | null {
	const settings = settingsStore.current;
	if (settings?.authPasswordMinLength === undefined) return null;
	return {
		minLength: settings.authPasswordMinLength,
		requireUppercase: settings.authPasswordRequireUppercase,
		requireLowercase: settings.authPasswordRequireLowercase,
		requireNumber: settings.authPasswordRequireNumber,
		requireSymbol: settings.authPasswordRequireSymbol
	};
}

const defaultPolicy: PasswordPolicy = {
	minLength: 12,
	requireUppercase: true,
	requireLowercase: true,
	requireNumber: true,
	requireSymbol: true
};

export function passwordRequirements(policy: PasswordPolicy = configuredPolicy() ?? defaultPolicy): string {
	const length = policy.minLength;
	const rules = [
		{ enabled: policy.requireUppercase, label: m.password_requirement_uppercase() },
		{ enabled: policy.requireLowercase, label: m.password_requirement_lowercase() },
		{ enabled: policy.requireNumber, label: m.password_requirement_number() },
		{ enabled: policy.requireSymbol, label: m.password_requirement_symbol() }
	]
		.filter((rule) => rule.enabled)
		.map((rule) => rule.label);

	if (rules.length === 0) return m.password_requirements_min_length({ length });
	return m.password_requirements_with_rules({
		length,
		rules: new Intl.ListFormat(getLocale(), { type: 'conjunction' }).format(rules)
	});
}

// Same character classes as the backend, where a space counts as a symbol. An unknown policy is left to the server.
function meetsConfiguredPolicy(password: string): boolean {
	const policy = configuredPolicy();
	if (!policy) return true;
	return (
		[...password].length >= policy.minLength &&
		(!policy.requireUppercase || /\p{Lu}/u.test(password)) &&
		(!policy.requireLowercase || /\p{Ll}/u.test(password)) &&
		(!policy.requireNumber || /\p{Nd}/u.test(password)) &&
		(!policy.requireSymbol || /[\p{P}\p{S}\p{White_Space}]/u.test(password))
	);
}

/** Passwords are never trimmed, and the current password is not held to the policy. */
export const changePasswordSchema = z
	.object({
		currentPassword: z.string().min(1, { error: () => m.common_required() }),
		newPassword: z
			.string()
			.min(1, { error: () => m.common_required() })
			.refine(meetsConfiguredPolicy, { error: () => passwordRequirements() }),
		confirmPassword: z.string()
	})
	.refine((data) => data.newPassword === data.confirmPassword, {
		path: ['confirmPassword'],
		error: () => m.account_passwords_dont_match()
	});
