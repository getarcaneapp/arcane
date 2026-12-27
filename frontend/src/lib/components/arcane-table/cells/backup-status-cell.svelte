<script lang="ts">
	import { Badge } from '@getarcaneapp/ui/badge';

	import type { SystemBackupRun } from '#lib/types/api.js';
	import { backupStatusLabel, backupStatusVariant } from '#lib/utils/backups.js';

	let { status }: { status: SystemBackupRun['status'] } = $props();
</script>

<Badge variant={backupStatusVariant(status)}>{backupStatusLabel(status)}</Badge>
