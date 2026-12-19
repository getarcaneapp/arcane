<script lang="ts">
	import { m } from '#lib/paraglide/messages.js';

	import GroupEditorPage from '../components/group-editor-page.svelte';

	let { data } = $props();
</script>

{#key data.group.id}
	<GroupEditorPage
		title={m.edit_group()}
		group={data.group}
		members={data.members}
		roleAssignments={data.roleAssignments}
		idpMappings={data.idpMappings}
		users={data.users}
		roles={data.roles}
		environments={data.environments}
	/>
{/key}
