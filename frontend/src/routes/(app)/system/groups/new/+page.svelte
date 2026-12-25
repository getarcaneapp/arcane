<script lang="ts">
	import { m } from '#lib/paraglide/messages.js';

	import GroupEditorPage from '../components/group-editor-page.svelte';

	let { data } = $props();
</script>

<GroupEditorPage
	title={m.create_group()}
	group={null}
	users={data.users}
	roles={data.roles}
	environments={data.environments}
/>
