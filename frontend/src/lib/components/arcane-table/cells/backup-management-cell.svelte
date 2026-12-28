<script lang="ts">
	import { Badge } from '@getarcaneapp/ui/badge';

	import type { SystemVolumeBackupHistoryEntry } from '#lib/types/api.js';
	import { backupManagementLabel } from '#lib/utils/backups.js';

	let { type }: { type?: SystemVolumeBackupHistoryEntry['type'] } = $props();
</script>

<Badge variant="purple">{backupManagementLabel(type)}</Badge>
