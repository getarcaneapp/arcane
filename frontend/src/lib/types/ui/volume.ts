import type { WorkspaceFileContent, WorkspaceFileEntry } from '../api';

export interface VolumeWorkspaceFileContent extends Omit<WorkspaceFileContent, 'readOnlyReason'> {
	readOnlyReason?: NonNullable<WorkspaceFileEntry['readOnlyReason']> | 'restore_pending';
}
