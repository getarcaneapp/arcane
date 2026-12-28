<script lang="ts">
	import type { SystemBackupRun } from '#lib/types/api.js';
	import { backupTriggerLabel } from '#lib/utils/backups.js';

	let { trigger }: { trigger: SystemBackupRun['trigger'] } = $props();
</script>

{backupTriggerLabel(trigger)}
