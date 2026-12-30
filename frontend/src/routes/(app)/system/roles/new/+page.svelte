<script lang="ts">
	import { m } from '#lib/paraglide/messages.js';

	import RoleEditorPage from '../components/role-editor-page.svelte';

	let { data } = $props();
</script>

<RoleEditorPage
	title={m.common_create_button({ resource: m.common_role() })}
	role={null}
	manifest={data.permissionsManifest}
/>
