<script lang="ts">
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import type { EnvironmentFailure, EnvironmentRef } from '@getarcaneapp/types';

	import EnvironmentIssues from '#lib/components/environment-issues.svelte';
	import EnvironmentDestinationSelect from '#lib/components/form/environment-destination-select.svelte';
	import { m } from '#lib/paraglide/messages.js';

	let {
		selectedId,
		environments,
		failedEnvironments,
		onRetry
	}: {
		selectedId: string;
		environments: (EnvironmentRef & { offline: boolean })[];
		failedEnvironments: EnvironmentFailure[];
		onRetry?: () => Promise<unknown>;
	} = $props();

	function select(environmentId: string | undefined) {
		const url = new URL(page.url.href);
		if (environmentId) url.searchParams.set('env', environmentId);
		else url.searchParams.delete('env');
		// oxvelte-disable-next-line svelte/no-navigation-without-resolve -- Only the current URL's query changes.
		void goto(url, { reset: false });
	}
</script>

<div class="flex flex-wrap items-center gap-x-3 gap-y-2">
	<span class="text-sm text-muted-foreground">{m.applying_settings_for()}</span>
	<EnvironmentDestinationSelect bind:value={() => selectedId, select} {environments} allOption />
	{#if failedEnvironments.length > 0}
		<EnvironmentIssues {failedEnvironments} {onRetry} />
		<span class="text-xs text-muted-foreground">{m.settings_skip_unavailable_agents()}</span>
	{/if}
</div>
