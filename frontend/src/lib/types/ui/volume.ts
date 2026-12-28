import type { WorkspaceFileContent, WorkspaceFileEntry } from '@getarcaneapp/types';

export interface VolumeWorkspaceFileContent extends Omit<WorkspaceFileContent, 'readOnlyReason'> {
	readOnlyReason?: NonNullable<WorkspaceFileEntry['readOnlyReason']> | 'restore_pending';
}
