<script lang="ts">
	import { goto } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { useQueryClient } from '@tanstack/svelte-query';
	import { toast } from 'svelte-sonner';

	import RoleEditor from '#lib/components/role-editor/role-editor.svelte';
	import { SettingsPageLayout } from '#lib/layouts/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { queryKeys } from '#lib/query/query-keys.js';
	import { roleService } from '#lib/services/role-service.js';
	import type { PermissionsManifest, Role } from '#lib/types/role.js';
	import type { RoleWritable } from '#lib/types/ui/role.js';
	import { handleApiResultWithCallbacks } from '#lib/utils/api.js';
	import { changedFields } from '#lib/utils/payload.js';
	import { tryCatch } from '#lib/utils/try-catch.js';

	type Props = {
		title: string;
		role: Role | null;
		manifest: PermissionsManifest;
		isLoading?: boolean;
		onClone?: () => void | Promise<void>;
	};

	let { title, role, manifest, isLoading = $bindable(false), onClone }: Props = $props();

	const queryClient = useQueryClient();

	function saveRole(payload: Pick<Role, RoleWritable>) {
		if (!role) return roleService.create(payload);
		return roleService.update(role.id, changedFields({ ...role, description: role.description ?? null }, payload));
	}

	async function handleSubmit(payload: Pick<Role, RoleWritable>) {
		isLoading = true;
		const resource = `${m.resource_role()} "${payload.name.trim() || role?.name || m.common_unknown()}"`;
		await handleApiResultWithCallbacks({
			result: await tryCatch(saveRole(payload)),
			message: role ? m.common_update_failed({ resource }) : m.common_create_failed({ resource }),
			setLoadingState: (value) => (isLoading = value),
			onSuccess: async () => {
				await queryClient.invalidateQueries({ queryKey: queryKeys.roles.root });
				toast.success(role ? m.common_update_success({ resource }) : m.common_create_success({ resource }));
				await goto(resolve('/(app)/system/roles'));
			}
		});
	}
</script>

<SettingsPageLayout {title} description={m.roles_subtitle()} pageType="form">
	{#snippet mainContent()}
		{#key role?.id ?? 'new'}
			<RoleEditor {role} {manifest} {isLoading} onSubmit={handleSubmit} {onClone} />
		{/key}
	{/snippet}
</SettingsPageLayout>
