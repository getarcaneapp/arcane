<script lang="ts">
	import { goto } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { untrack } from 'svelte';
	import { z } from 'zod/v4';

	import { ArcaneButton } from '#lib/components/arcane-button/index.js';
	import SettingsRow from '#lib/components/settings/settings-row.svelte';
	import SettingsSection from '#lib/components/settings/settings-section.svelte';
	import { Badge } from '#lib/components/ui/badge/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import { useUnsavedChangesGuard } from '#lib/hooks/use-unsaved-changes-guard.svelte.js';
	import { CopyIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import type { Role, PermissionsManifest } from '#lib/types/role.js';
	import type { RoleWritable } from '#lib/types/ui/role.js';
	import { normalizePermissionSelection } from '#lib/utils/permissions.js';
	import { createForm, preventDefault } from '#lib/utils/settings.svelte.js';

	import PermissionPicker from './permission-picker.svelte';

	type Props = {
		role: Role | null;
		manifest: PermissionsManifest;
		isLoading?: boolean;
		onSubmit: (data: Pick<Role, RoleWritable>) => void | Promise<void>;
		onClone?: () => void;
	};

	let { role, manifest, isLoading = false, onSubmit, onClone }: Props = $props();

	const isBuiltIn = $derived(role?.builtIn ?? false);
	const totalPermissions = $derived(manifest.resources.reduce((sum, r) => sum + r.actions.length, 0));

	const formSchema = z.object({
		name: z.string().min(1, m.common_name_required()),
		description: z.string().optional().default(''),
		permissions: z.array(z.string()).min(1, m.pick_at_least_one_permission())
	});

	const form = createForm<typeof formSchema>(
		formSchema,
		untrack(() => ({
			name: role?.name ?? '',
			description: role?.description ?? '',
			permissions: normalizePermissionSelection(manifest, role?.permissions ?? [])
		}))
	);

	const selectedCount = $derived(form.inputs.permissions?.value?.length ?? 0);

	function snapshot() {
		const { name, description, permissions } = form.inputs;
		return JSON.stringify([name.value, description.value, permissions.value.toSorted()]);
	}

	const initialSnapshot = untrack(snapshot);
	let isSubmitting = $state(false);

	// Released while saving so the page's redirect after a successful save is not blocked.
	useUnsavedChangesGuard(() => !isSubmitting && snapshot() !== initialSnapshot);

	async function handleSubmit() {
		if (isBuiltIn || isSubmitting) return;
		const data = form.validate();
		if (!data) return;
		isSubmitting = true;
		try {
			await onSubmit({
				name: data.name,
				description: data.description || null,
				permissions: data.permissions
			});
		} finally {
			isSubmitting = false;
		}
	}
</script>

<form onsubmit={preventDefault(handleSubmit)} novalidate class="grid grid-cols-1 gap-6 lg:grid-cols-aside-80">
	<SettingsSection title={m.roles_details_section()}>
		{#snippet actions()}
			<Badge variant={isBuiltIn ? 'blue' : 'green'} size="sm">{isBuiltIn ? m.roles_built_in() : m.custom()}</Badge>
		{/snippet}
		<SettingsRow layout="wide" for="role-name" label={m.common_name()} error={form.inputs.name.error}>
			{#snippet children({ describedBy, errorId })}
				<Input
					id="role-name"
					placeholder={m.roles_name_placeholder()}
					disabled={isBuiltIn || isLoading}
					bind:value={form.inputs.name.value}
					aria-invalid={!!form.inputs.name.error}
					aria-describedby={describedBy}
					aria-errormessage={errorId}
				/>
			{/snippet}
		</SettingsRow>
		<SettingsRow
			layout="wide"
			for="role-description"
			label={m.common_description()}
			error={form.inputs.description.error}
		>
			{#snippet children({ describedBy, errorId })}
				<Input
					id="role-description"
					placeholder={m.roles_description_placeholder()}
					disabled={isBuiltIn || isLoading}
					bind:value={form.inputs.description.value}
					aria-invalid={!!form.inputs.description.error}
					aria-describedby={describedBy}
					aria-errormessage={errorId}
				/>
			{/snippet}
		</SettingsRow>
		<div class="flex flex-col gap-3 px-5 py-4">
			<p class="text-xs text-muted-foreground">
				{m.roles_permissions_count({ count: selectedCount, total: totalPermissions })}
			</p>
			{#if form.inputs.permissions?.error}
				<p class="text-xs font-medium text-destructive">{form.inputs.permissions.error}</p>
			{/if}
			{#if isBuiltIn}
				<p class="text-xs text-muted-foreground">{m.roles_built_in_note()}</p>
			{/if}
			{#if isBuiltIn && onClone}
				<ArcaneButton
					action="base"
					tone="outline"
					type="button"
					class="h-auto min-h-9 w-full text-center whitespace-normal"
					icon={CopyIcon}
					onclick={onClone}
					customLabel={m.roles_clone_button()}
					disabled={isLoading}
				/>
			{/if}
			{#if !isBuiltIn}
				<div class="flex flex-wrap gap-2">
					<ArcaneButton
						action="cancel"
						tone="outline"
						type="button"
						class="flex-1"
						disabled={isLoading}
						onclick={() => goto(resolve('/(app)/system/roles'))}
					/>
					<ArcaneButton
						action={role ? 'save' : 'create'}
						type="submit"
						class="flex-1"
						customLabel={role ? m.roles_save_changes() : undefined}
						loading={isLoading}
						disabled={isLoading}
					/>
				</div>
			{/if}
		</div>
	</SettingsSection>

	<div>
		<PermissionPicker {manifest} bind:selected={form.inputs.permissions.value} disabled={isBuiltIn || isLoading} />
	</div>
</form>
