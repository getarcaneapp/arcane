<script lang="ts">
	import { Spinner } from '@getarcaneapp/ui/spinner';
	import type { Snippet } from 'svelte';

	import EnvironmentSettingsScopeBar from '#lib/components/settings/environment-settings-scope-bar.svelte';
	import { EmptyState } from '#lib/components/states/index.js';
	import { setSettingsReadOnly } from '#lib/hooks/settings-form-context.js';
	import { useEnvironmentSettingsScope } from '#lib/hooks/use-environment-settings-scope.svelte.js';
	import { ConnectionIcon } from '#lib/icons/index.js';
	import { SettingsPageLayout } from '#lib/layouts/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { hasPermission } from '#lib/utils/auth.js';

	import type { EnvironmentSettingsValues } from './environment-form-schema';
	import EnvironmentSettingsForm from './environment-settings-form.svelte';
	import type { EnvironmentSettingsContent } from './tab-props';

	let {
		title,
		description,
		keys,
		permissions = [],
		content
	}: {
		title: string;
		description?: string;
		keys: (keyof EnvironmentSettingsValues)[];
		permissions?: string[];
		content: Snippet<[EnvironmentSettingsContent, ReturnType<typeof useEnvironmentSettingsScope>]>;
	} = $props();

	const scope = useEnvironmentSettingsScope(() => permissions);
	const readOnly = $derived(
		scope.entries.some(
			({ environment, settings }) => settings.readOnly || !hasPermission('environment-settings:update', environment.id)
		)
	);
	setSettingsReadOnly(() => readOnly);
</script>

<SettingsPageLayout {title} {description} showReadOnlyTag={readOnly}>
	{#snippet mainContent()}
		<div class="space-y-6">
			<EnvironmentSettingsScopeBar
				selectedId={scope.selectedId}
				environments={scope.environments}
				failedEnvironments={scope.failedEnvironments}
				onRetry={scope.retry}
			/>
			{#if scope.isLoading}
				<div class="flex h-32 items-center justify-center">
					<Spinner class="size-8" />
				</div>
			{:else if scope.entries.length === 0}
				<EmptyState icon={ConnectionIcon} title={m.environments_settings_offline_title()} />
			{:else}
				{#key scope.version}
					<EnvironmentSettingsForm {scope} {keys} {content} {readOnly} />
				{/key}
			{/if}
		</div>
	{/snippet}
</SettingsPageLayout>
