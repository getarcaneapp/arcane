import type {
	MessageResponse,
	ProjectWorkspaceUpdateManifest,
	Workspace,
	WorkspaceFileContent
} from '@getarcaneapp/types';

import { createWorkspaceFormData } from '#lib/utils/workspace-files.js';

import BaseAPIService from './api-service';

class ProjectWorkspaceService extends BaseAPIService {
	async getWorkspace(projectId: string, path: string, environmentId: string): Promise<Workspace> {
		return this.handleResponse(
			this.api.get(`/agents/${environmentId}/projects/${projectId}/workspace`, {
				cache: 'no-store',
				params: { path }
			})
		);
	}

	async getWorkspaceFile(
		projectId: string,
		relativePath: string,
		environmentId: string
	): Promise<WorkspaceFileContent> {
		return this.handleResponse(
			this.api.get(`/agents/${environmentId}/projects/${projectId}/workspace/file`, {
				cache: 'no-store',
				params: { relativePath }
			})
		);
	}

	async updateWorkspace(
		projectId: string,
		manifest: ProjectWorkspaceUpdateManifest,
		files: File[],
		environmentId: string
	): Promise<MessageResponse> {
		const form = createWorkspaceFormData(manifest, files);
		return this.handleResponse(this.api.patch(`/agents/${environmentId}/projects/${projectId}/workspace`, form));
	}

	async downloadWorkspaceFile(projectId: string, relativePath: string, environmentId: string): Promise<void> {
		await this.downloadFile(`/agents/${environmentId}/projects/${projectId}/workspace/file/download`, { relativePath });
	}
}

export const projectWorkspaceService = new ProjectWorkspaceService();
