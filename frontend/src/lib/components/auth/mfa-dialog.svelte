<script lang="ts">
	import { ArcaneButton } from '@getarcaneapp/ui/arcane-button';
	import { ResponsiveDialog } from '@getarcaneapp/ui/responsive-dialog';

	import { ShieldCheckIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';

	let {
		open = $bindable(false),
		enabled,
		totpEnabled,
		passkeyCount,
		recoveryCodesRemaining,
		onEnable,
		onDisable,
		onRegenerate
	}: {
		open: boolean;
		enabled: boolean;
		totpEnabled: boolean;
		passkeyCount: number;
		recoveryCodesRemaining: number;
		onEnable: () => void;
		onDisable: () => void;
		onRegenerate: () => void;
	} = $props();

	const disableTitle = $derived(totpEnabled ? m.account_passkey_mfa_disable() : m.account_passkey_mfa_disable_title());

	// Every action funnels through step-up, which opens its own dialog: close this
	// one first so the two never stack.
	function run(action: () => void) {
		open = false;
		action();
	}
</script>

<ResponsiveDialog
	bind:open
	description={enabled ? m.account_passkey_mfa_disable_description() : m.account_passkey_mfa_description()}
	contentClass="sm:max-w-md"
>
	{#snippet title()}
		<span class="flex items-center gap-2">
			<ShieldCheckIcon class="size-5 text-primary" />
			{enabled ? disableTitle : m.account_passkey_mfa_title()}
		</span>
	{/snippet}

	<div class="space-y-3 text-sm text-muted-foreground">
		{#if enabled}
			<p>
				{recoveryCodesRemaining === 1
					? m.account_passkey_mfa_recovery_codes_remaining_one()
					: m.account_passkey_mfa_recovery_codes_remaining({ count: recoveryCodesRemaining })}
			</p>
			<ArcaneButton
				action="refresh"
				customLabel={m.account_passkey_mfa_regenerate()}
				onclick={() => run(onRegenerate)}
			/>
		{:else if passkeyCount === 0}
			<p>{m.account_passkey_mfa_requires_passkey()}</p>
		{:else}
			<p>{m.account_passkey_mfa_ready()}</p>
		{/if}
	</div>

	{#snippet footer()}
		<ArcaneButton action="cancel" tone="outline" onclick={() => (open = false)} />
		{#if enabled}
			<ArcaneButton
				action="remove"
				icon={ShieldCheckIcon}
				customLabel={m.account_passkey_mfa_disable()}
				onclick={() => run(onDisable)}
			/>
		{:else}
			<ArcaneButton
				action="confirm"
				icon={ShieldCheckIcon}
				customLabel={m.account_passkey_mfa_enable()}
				disabled={passkeyCount === 0}
				onclick={() => run(onEnable)}
			/>
		{/if}
	{/snippet}
</ResponsiveDialog>
