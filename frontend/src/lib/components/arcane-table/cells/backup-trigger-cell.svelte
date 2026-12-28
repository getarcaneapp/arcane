<script lang="ts">
	import type { SystemBackupRun } from '@getarcaneapp/types';

	import { backupTriggerLabel } from '#lib/utils/backups.js';

	let { trigger }: { trigger: SystemBackupRun['trigger'] } = $props();
</script>

{backupTriggerLabel(trigger)}
