<script lang="ts">
	import { m } from '#lib/paraglide/messages.js';

	import RoleEditorPage from '../components/role-editor-page.svelte';

	let { data } = $props();
</script>

<RoleEditorPage title={m.roles_create_title()} role={null} manifest={data.permissionsManifest} />
