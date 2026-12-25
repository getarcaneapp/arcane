<script lang="ts">
	import type { Snippet } from 'svelte';
	import { untrack } from 'svelte';
	import { toast } from 'svelte-sonner';
	import { z } from 'zod/v4';

	import type { useEnvironmentSettingsScope } from '#lib/hooks/use-environment-settings-scope.svelte.js';
	import { m } from '#lib/paraglide/messages.js';
	import { gitSyncLimitKeys } from '#lib/services/settings-service.js';
	import type { SettingKey } from '#lib/types/settings.js';
	import type { MixedSettingValue } from '#lib/types/ui/settings.js';
	import { changedFields } from '#lib/utils/payload.js';
	import { createSettingsForm } from '#lib/utils/settings-form.js';

	import {
		environmentSettingsSchema,
		requireDiskCriticalAboveWarning,
		requireTrivyServerUrl,
		type EnvironmentSettingsValues
	} from './environment-form-schema';
	import type { EnvironmentSettingsContent } from './tab-props';

	type SettingsFormKey = keyof EnvironmentSettingsValues;

	let {
		scope,
		keys,
		content,
		readOnly
	}: {
		scope: ReturnType<typeof useEnvironmentSettingsScope>;
		keys: SettingsFormKey[];
		readOnly: boolean;
		content: Snippet<[EnvironmentSettingsContent, ReturnType<typeof useEnvironmentSettingsScope>]>;
	} = $props();

	function valueGroups(key: SettingKey) {
		// Older agents can omit settings they don't support.
		const supported = scope.entries.filter(
			({ settings }) => settings.meta[key]?.scope === 'environment' && settings.values[key] !== undefined
		);
		return Map.groupBy(supported, ({ settings }) => JSON.stringify(settings.values[key] ?? ''));
	}

	const { settings, values, formKeys, mixedKeys } = untrack(() => {
		const settings = scope.settings!;
		const formKeys = keys.filter((key) => key in settings.values);
		return {
			settings,
			values: settings.values,
			formKeys,
			mixedKeys: formKeys.filter((key) => key !== 'depotToken' && valueGroups(key as SettingKey).size > 1)
		};
	});

	const blankMixedKeys = mixedKeys.filter(
		(key) =>
			(typeof values[key as SettingKey] === 'string' || Array.isArray(values[key as SettingKey])) &&
			key !== 'trivyNetwork' &&
			!(environmentSettingsSchema.shape[key] instanceof z.ZodEnum)
	);
	// These fields start as null, shown as "Mixed" or as an unset Git limit, and null leaves each saved value alone.
	// Clearing one puts it back in that state. Any other number field rejects null, because there it was cleared.
	// An empty Git limit leaves per-sync values in control. Entering the placeholder makes it agent-wide.
	const nullableKeys = untrack(() =>
		formKeys.filter((key) => {
			if (mixedKeys.includes(key)) return !blankMixedKeys.includes(key);
			const settingKey = key as SettingKey;
			return (
				gitSyncLimitKeys.has(settingKey) &&
				scope.entries.some(({ settings }) => settings.meta[settingKey]?.source === 'default')
			);
		})
	);

	const currentSettings = Object.fromEntries(
		formKeys.map((key) => {
			if (nullableKeys.includes(key)) return [key, null];
			if (blankMixedKeys.includes(key) || key === 'depotToken')
				return [key, Array.isArray(values[key as SettingKey]) ? [] : ''];
			return [key, values[key as SettingKey]];
		})
	) as EnvironmentSettingsValues;

	const schema = environmentSettingsSchema
		.pick(Object.fromEntries(formKeys.map((key) => [key, true] as const)) as Partial<Record<SettingsFormKey, true>>)
		.extend(Object.fromEntries(nullableKeys.map((key) => [key, z.nullable(environmentSettingsSchema.shape[key])])))
		.superRefine((data, ctx) => {
			if (!mixedKeys.includes('trivyServerUrl')) requireTrivyServerUrl(data, ctx);
			requireDiskCriticalAboveWarning(
				data,
				scope.entries.map((entry) => entry.settings.values),
				ctx
			);
			if (data['buildProvider'] !== 'depot') return;
			const projectId = data['depotProjectId'];
			const token = data['depotToken'];
			const keepProjects =
				mixedKeys.includes('depotProjectId') &&
				scope.entries.every((entry) => entry.settings.values.depotProjectId?.trim());
			if (!(typeof projectId === 'string' && projectId.trim()) && !keepProjects)
				ctx.addIssue({ code: 'custom', path: ['depotProjectId'], message: m.common_required() });
			if (
				!(typeof token === 'string' && token.trim()) &&
				!scope.entries.every(({ settings }) => settings.values.depotToken?.trim())
			)
				ctx.addIssue({ code: 'custom', path: ['depotToken'], message: m.common_required() });
		}) as unknown as typeof environmentSettingsSchema;

	const { formInputs } = createSettingsForm({
		schema,
		currentSettings,
		onSave: (data) => {
			const changes = changedFields(currentSettings, data);
			if (data.buildProvider !== 'depot') {
				delete changes.depotProjectId;
				delete changes.depotToken;
			}
			return scope.save(changes);
		},
		onReset: () => toast.info(m.changes_reset()),
		readOnly: untrack(() => readOnly)
	});

	function mixed(key: SettingKey): MixedSettingValue[] | undefined {
		const formKey = key as SettingsFormKey;
		if (
			!mixedKeys.includes(formKey) ||
			JSON.stringify(formInputs[formKey]?.value) !== JSON.stringify(currentSettings[formKey])
		)
			return undefined;
		return [...valueGroups(key).values()].map((entries) => {
			const value = entries[0]!.settings.values[key] ?? '';
			let label = String(value ?? '') || m.not_set();
			if (typeof value === 'boolean') label = value ? m.common_enabled() : m.common_disabled();
			if (Array.isArray(value)) label = value.map((entry) => entry.path).join(', ') || m.not_set();
			if (settings.meta[key]?.sensitive) label = m.hidden();
			return {
				label,
				environments: entries.map((entry) => entry.environment.name),
				apply: () => {
					const input = formInputs[formKey];
					if (input) input.value = value as never;
				}
			};
		});
	}
</script>

{@render content(
	{
		formInputs,
		mixed,
		lock: scope.lock,
		settings,
		environmentId: scope.primaryId
	},
	scope
)}
