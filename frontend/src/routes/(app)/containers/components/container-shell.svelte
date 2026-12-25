<script lang="ts">
	import { page } from '$app/state';
	import { SvelteURLSearchParams } from 'svelte/reactivity';

	import TerminalControls from '#lib/components/terminal/terminal-controls.svelte';
	import Terminal from '#lib/components/terminal/terminal.svelte';
	import * as Card from '#lib/components/ui/card/index.js';
	import { TerminalIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import settingsStore from '#lib/stores/config-store.svelte.js';
	import { environmentStore } from '#lib/stores/environment.store.svelte.js';
	import userStore from '#lib/stores/user-store.svelte.js';
	import type { ContainerConfig } from '#lib/types/container.js';
	import { scopedStreamNeedsAgentUpgrade } from '#lib/utils/auth.js';
	import { COMPOSE_PROJECT_LABEL, COMPOSE_SERVICE_LABEL } from '#lib/utils/docker.js';
	import { saveUserPreferences } from '#lib/utils/user-preferences.js';

	let {
		containerId,
		config,
		environmentId,
		labels,
		name
	}: {
		containerId: string | undefined;
		config: ContainerConfig;
		environmentId: string;
		labels: Record<string, string> | null | undefined;
		name: string | undefined;
	} = $props();

	const maxSavedChoices = 1000;
	const preferences = $derived(userStore.current?.preferences ?? {});

	function withSavedChoice(saved: Record<string, string> | undefined, key: string, value: string) {
		const others = Object.entries(saved ?? {}).filter(([savedKey]) => savedKey !== key);
		if (!value) return Object.fromEntries(others);
		return Object.fromEntries([...others, [key, value]].slice(-maxSavedChoices));
	}

	// Keyed by compose service (or container name) so the choice survives container recreation.
	const shellKey = $derived.by(() => {
		const envId = environmentId;
		const project = labels?.[COMPOSE_PROJECT_LABEL];
		const service = labels?.[COMPOSE_SERVICE_LABEL];
		if (project && service) return `${envId}:${project}/${service}`;
		if (name) return `${envId}:${name}`;
		return undefined;
	});

	let attachMode = $state(false);
	let detached = $derived(attachMode);
	let selectedShell = $derived(
		(shellKey && preferences.terminalShells?.[shellKey]) ||
			preferences.defaultShell ||
			settingsStore.current?.defaultShell ||
			'/bin/sh'
	);
	let selectedUser = $derived((shellKey && preferences.terminalUsers?.[shellKey]) || '');
	let reconnectKey = $state(0);
	const websocketUrl = $derived.by(() => {
		if (!containerId || detached) return '';
		let protocol = 'ws:';
		if (page.url.protocol === 'https:') protocol = 'wss:';
		const base = `${protocol}//${page.url.host}/api/agents/${environmentId}/ws/containers/${containerId}`;
		if (attachMode) return `${base}/attach`;
		if (!selectedShell || selectedShell === 'custom') return '';
		const query = new SvelteURLSearchParams({ shell: selectedShell });
		if (selectedUser) query.set('user', selectedUser);
		return `${base}/terminal?${query}`;
	});

	let isConnected = $derived.by(() => {
		void websocketUrl;
		return false;
	});

	function handleShellChange(shell: string) {
		selectedShell = shell;
		if (shellKey)
			void saveUserPreferences({ terminalShells: withSavedChoice(preferences.terminalShells, shellKey, shell) });
	}

	function handleUserChange(user: string) {
		selectedUser = user;
		if (shellKey)
			void saveUserPreferences({ terminalUsers: withSavedChoice(preferences.terminalUsers, shellKey, user) });
	}

	function handleReconnect() {
		detached = false;
		reconnectKey += 1;
		isConnected = false;
	}
</script>

<Card.Root>
	<Card.Header icon={TerminalIcon}>
		<div class="flex flex-1 flex-col gap-4 sm:flex-row sm:items-start sm:justify-between">
			<div class="flex flex-col gap-1.5">
				<div class="flex items-center gap-2">
					<Card.Title>
						<h2>
							{m.common_shell()}
						</h2>
					</Card.Title>
					{#if isConnected}
						<div class="flex items-center gap-2">
							<div class="size-2 animate-pulse rounded-full bg-success"></div>
							<span class="text-xs font-semibold text-success sm:text-sm">
								{attachMode ? m.attached() : m.common_live()}
							</span>
						</div>
					{/if}
				</div>
				<Card.Description>
					{#if attachMode}
						{config.openStdin ? m.shared_console_warning() : m.stdin_closed_description()}
						{#if config.openStdin && config.stdinOnce}
							<span class="block text-warning">{m.stdin_once_warning()}</span>
						{/if}
					{:else}
						{m.shell_interactive_access()}
					{/if}
				</Card.Description>
			</div>
			<TerminalControls
				bind:attachMode
				connected={isConnected}
				onDetach={() => (detached = true)}
				bind:selectedShell
				bind:selectedUser
				onShellChange={handleShellChange}
				onUserChange={handleUserChange}
				onReconnect={handleReconnect}
			/>
		</div>
	</Card.Header>
	{#if scopedStreamNeedsAgentUpgrade(environmentId, 'containers:exec')}
		<div class="flex flex-col items-center gap-1 p-4 text-center" role="status">
			<span class="font-semibold text-destructive">{m.common_unavailable()}</span>
			<span class="text-muted-foreground">{m.agent_upgrade_required_scoped_stream()}</span>
		</div>
	{:else if websocketUrl}
		<div class="overflow-hidden p-2">
			<div class="h-full overflow-hidden rounded-lg border">
				{#await environmentStore.ready then}
					{#key `${attachMode}:${reconnectKey}`}
						<Terminal
							{websocketUrl}
							tty={!attachMode || !!config.tty}
							readOnly={attachMode && !config.openStdin}
							height="calc(100vh - 320px)"
							bind:connected={isConnected}
						/>
					{/key}
				{/await}
			</div>
		</div>
	{/if}
</Card.Root>
