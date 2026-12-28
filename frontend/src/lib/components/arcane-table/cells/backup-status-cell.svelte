<script lang="ts">
	import type { SystemBackupRun } from '@getarcaneapp/types';
	import { Badge } from '@getarcaneapp/ui/badge';

	import { backupStatusLabel, backupStatusVariant } from '#lib/utils/backups.js';

	let { status }: { status: SystemBackupRun['status'] } = $props();
</script>

<Badge variant={backupStatusVariant(status)}>{backupStatusLabel(status)}</Badge>
