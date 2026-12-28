<script lang="ts">
	import type { SystemVolumeBackupHistoryEntry } from '@getarcaneapp/types';
	import { Badge } from '@getarcaneapp/ui/badge';

	import { backupManagementLabel } from '#lib/utils/backups.js';

	let { type }: { type?: SystemVolumeBackupHistoryEntry['type'] } = $props();
</script>

<Badge variant="purple">{backupManagementLabel(type)}</Badge>
