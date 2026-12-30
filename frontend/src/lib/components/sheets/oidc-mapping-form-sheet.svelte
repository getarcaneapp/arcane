<script lang="ts">
	import type { Environment, OidcRoleMapping, OidcRoleMappingBody, Role } from '@getarcaneapp/types';
	import * as ResponsiveDialog from '@getarcaneapp/ui/responsive-dialog';
	import { untrack } from 'svelte';
	import { z } from 'zod/v4';

	import FormInput from '#lib/components/form/form-input.svelte';
	import RoleScopeSelects from '#lib/components/sheets/role-scope-selects.svelte';
	import SheetFooterActions from '#lib/components/sheets/sheet-footer-actions.svelte';
	import { m } from '#lib/paraglide/messages.js';
	import { GLOBAL_ENVIRONMENT_OPTION_ID } from '#lib/utils/options.js';
	import { createForm, preventDefault } from '#lib/utils/settings.svelte.js';

	type Props = {
		open: boolean;
		mappingToEdit: OidcRoleMapping | null;
		roles: Role[];
		environments: Environment[];
		isLoading: boolean;
		onSubmit: (data: Required<Pick<OidcRoleMapping, keyof OidcRoleMappingBody>>) => void;
	};

	let { open = $bindable(false), mappingToEdit, roles, environments, isLoading, onSubmit }: Props = $props();

	const isEditMode = $derived(!!mappingToEdit);

	const formSchema = z.object({
		claimValue: z.string().trim().min(1, m.oidc_mappings_claim_required()),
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

	const form = $derived.by(() => {
		void open;
		return createForm(formSchema, untrack(formValues));
	});

	function handleSubmit() {
		const data = form.validate();
		if (!data) return;
		onSubmit({
			claimValue: data.claimValue,
			roleId: data.roleId,
			environmentId: data.environmentId === GLOBAL_ENVIRONMENT_OPTION_ID ? null : data.environmentId
		});
	}
</script>

<ResponsiveDialog.Root
	bind:open
	variant="sheet"
	title={
		isEditMode ? m.oidc_mappings_edit_title() : m.common_create_button({ resource: m.resource_oidc_mapping_cap() })
	}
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
			loading={isLoading}
			editing={isEditMode}
			submitLabel={isEditMode ? m.common_save_changes() : undefined}
			submitForm="oidc-mapping-form"
		/>
	{/snippet}
</ResponsiveDialog.Root>
