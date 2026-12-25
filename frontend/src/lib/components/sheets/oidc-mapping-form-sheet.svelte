<script lang="ts">
	import { untrack } from 'svelte';
	import { z } from 'zod/v4';

	import FormInput from '#lib/components/form/form-input.svelte';
	import RoleScopeSelects from '#lib/components/sheets/role-scope-selects.svelte';
	import SheetFooterActions from '#lib/components/sheets/sheet-footer-actions.svelte';
	import * as ResponsiveDialog from '#lib/components/ui/responsive-dialog/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import type { Environment } from '#lib/types/environment.js';
	import type { OidcRoleMapping, Role } from '#lib/types/role.js';
	import type { OidcRoleMappingWritable } from '#lib/types/ui/role.js';
	import { GLOBAL_ENVIRONMENT_OPTION_ID } from '#lib/utils/options.js';
	import { createForm, preventDefault } from '#lib/utils/settings.svelte.js';

	type Props = {
		open: boolean;
		mappingToEdit: OidcRoleMapping | null;
		roles: Role[];
		environments: Environment[];
		isLoading: boolean;
		onSubmit: (data: Required<Pick<OidcRoleMapping, OidcRoleMappingWritable>>) => void;
	};

	let { open = $bindable(false), mappingToEdit, roles, environments, isLoading, onSubmit }: Props = $props();

	const isEditMode = $derived(!!mappingToEdit);

	const formSchema = z.object({
		claimValue: z.string().min(1, m.oidc_mappings_claim_required()),
		roleId: z.string().min(1, m.oidc_mappings_role_required()),
		environmentId: z.string()
	});

	function formValues() {
		return {
			claimValue: mappingToEdit?.claimValue ?? '',
			roleId: mappingToEdit?.roleId ?? roles[0]?.id ?? '',
			environmentId: mappingToEdit?.environmentId ?? GLOBAL_ENVIRONMENT_OPTION_ID
		};
	}

	const form = createForm<typeof formSchema>(formSchema, untrack(formValues));

	function handleSubmit() {
		const data = form.validate();
		if (!data) return;
		onSubmit({
			claimValue: data.claimValue,
			roleId: data.roleId,
			environmentId: data.environmentId === GLOBAL_ENVIRONMENT_OPTION_ID ? null : data.environmentId
		});
	}

	function handleOpenChange(newOpenState: boolean) {
		open = newOpenState;
		if (!newOpenState) {
			form.reset(formValues());
		}
	}
</script>

<ResponsiveDialog.Root
	bind:open
	onOpenChange={handleOpenChange}
	variant="sheet"
	title={isEditMode ? m.oidc_mappings_edit_title() : m.oidc_mappings_create_title()}
	description={m.oidc_mappings_subtitle()}
	contentClass="sm:max-w-125"
>
	<form id="oidc-mapping-form" onsubmit={preventDefault(handleSubmit)} novalidate class="grid gap-4 py-6">
		<FormInput
			label={m.claim_value()}
			type="text"
			placeholder={m.oidc_mappings_claim_placeholder()}
			disabled={isLoading}
			bind:input={form.inputs.claimValue}
		/>

		<RoleScopeSelects
			idPrefix="oidc-mapping"
			scopeLabel={m.oidc_mappings_scope_label()}
			{roles}
			globalLabel={m.global_org_wide()}
			{environments}
			bind:role={form.inputs.roleId}
			bind:environment={form.inputs.environmentId}
			disabled={isLoading}
		/>
	</form>

	{#snippet footer()}
		<SheetFooterActions
			bind:open
			onCancel={() => handleOpenChange(false)}
			loading={isLoading}
			editing={isEditMode}
			submitLabel={isEditMode ? m.common_save_changes() : undefined}
			submitForm="oidc-mapping-form"
		/>
	{/snippet}
</ResponsiveDialog.Root>
