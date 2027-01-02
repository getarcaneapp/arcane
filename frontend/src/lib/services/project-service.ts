import type {
	CreateProjectBackupRequest,
	ExportProjectArchive,
	ImportProjectArchive,
	MessageResponse,
	PaginatedProject,
	PaginatedProjectBackup,
	PaginatedProjectRevision,
	Project,
	ProjectBackup,
	ProjectBackupPolicyCollection,
	ProjectDeployOptions,
	ProjectEdit,
	ProjectExportOptions,
	ProjectRevisionDetail,
	ProjectStatusCounts,
	ProjectTag,
	ProjectTagOption,
	ProjectTransferPreflight,
	ProjectTransferRequest,
	ProjectTransferResource,
	ProjectTransferStarted,
	ProjectURL,
	ProjectUpdateInfo,
	ProjectsDirectoryStatus,
	RestoreProjectBackupAsNewRequest,
	RestoreProjectBackupRequest,
	UpdateProjectBackupPolicy,
	UploadSession
} from '@getarcaneapp/types';

import { m } from '#lib/paraglide/messages.js';
import type { SearchPaginationSortRequest } from '#lib/types/ui/pagination.js';
import type { OperationStreamFrame } from '#lib/types/ui/stream.js';
import type { UploadProgressCallback } from '#lib/types/ui/upload.js';
import type { WorkspaceFileDraft } from '#lib/types/ui/workspace.js';
import { downloadFromUrl } from '#lib/utils/browser-download.js';
import { readNdjsonStream } from '#lib/utils/streaming.js';
import { transformPaginationParams } from '#lib/utils/tables.js';
import { tryCatch } from '#lib/utils/try-catch.js';

import BaseAPIService, { type APIRequestConfig, withSessionSignal } from './api-service';
import { uploadService } from './upload-service';

class ProjectService extends BaseAPIService {
	async getProjectsForEnvironment(
		environmentId: string,
		options?: SearchPaginationSortRequest,
		config?: APIRequestConfig
	): Promise<PaginatedProject> {
		const params = transformPaginationParams(options);
		const res = await this.api.get<PaginatedProject>(`/agents/${environmentId}/projects`, { ...config, params });
		return res.data;
	}

	deployProject(
		projectId: string,
		mode: 'up' | 'redeploy',
		options: ProjectDeployOptions | undefined,
		environmentId: string
	): Promise<Project>;
	deployProject(
		projectId: string,
		mode: 'up' | 'redeploy',
		onLine: (data: unknown) => void,
		options: ProjectDeployOptions | undefined,
		environmentId: string
	): Promise<Project>;
	async deployProject(
		projectId: string,
		mode: 'up' | 'redeploy',
		onLineOrOptions: ((data: unknown) => void) | ProjectDeployOptions | undefined,
		optionsOrEnvironmentId: ProjectDeployOptions | string | undefined,
		maybeEnvironmentId?: string
	): Promise<Project> {
		let onLine: ((data: unknown) => void) | undefined;
		let options = onLineOrOptions as ProjectDeployOptions | undefined;
		let environmentId = optionsOrEnvironmentId as string;
		if (typeof onLineOrOptions === 'function') {
			onLine = onLineOrOptions;
			options = optionsOrEnvironmentId as ProjectDeployOptions | undefined;
			environmentId = maybeEnvironmentId as string;
		}
		const url = `/api/agents/${environmentId}/projects/${encodeURIComponent(projectId)}/deploy?action=${mode}`;

		await this.postProjectStream(url, options ?? {}, onLine, {
			startFailed: (status) => m.progress_deploy_failed_to_start({ status }),
			streamFailed: () => m.progress_deploy_failed()
		});

		// The deploy stream doesn't return the project object; fetch fresh details.
		return this.getProjectForEnvironment(environmentId, projectId);
	}

	async downProject(projectName: string, environmentId: string): Promise<Project> {
		return this.handleResponse(
			this.api.post(`/agents/${environmentId}/projects/${encodeURIComponent(projectName)}`, undefined, {
				params: { action: 'down' }
			})
		);
	}

	async startProject(projectId: string, environmentId: string, services?: string[]): Promise<MessageResponse> {
		const params = new URLSearchParams({ action: 'start' });
		for (const service of services ?? []) {
			params.append('services', service);
		}
		return this.handleResponse(
			this.api.post(`/agents/${environmentId}/projects/${encodeURIComponent(projectId)}`, undefined, { params })
		);
	}

	async stopProject(projectId: string, environmentId: string, services?: string[]): Promise<MessageResponse> {
		const params = new URLSearchParams({ action: 'stop' });
		for (const service of services ?? []) {
			params.append('services', service);
		}
		return this.handleResponse(
			this.api.post(`/agents/${environmentId}/projects/${encodeURIComponent(projectId)}`, undefined, { params })
		);
	}

	async createProject(
		projectName: string,
		composeContent: string,
		envContent: string | undefined,
		workspaceFiles: WorkspaceFileDraft[] = [],
		tags: ProjectTag[] = [],
		environmentId: string,
		directory?: string
	): Promise<Project> {
		const form = new FormData();
		const uploads: File[] = [];
		const fileChanges = workspaceFiles.map((file) => {
			if (file.isDirectory) return { operation: 'create_folder' as const, relativePath: file.relativePath };
			const uploadIndex = uploads.length;
			uploads.push(file.file ?? new File([file.content ?? ''], file.relativePath));
			return { operation: 'create_file' as const, relativePath: file.relativePath, uploadIndex };
		});
		form.append(
			'project',
			JSON.stringify({
				name: projectName,
				composeContent,
				envContent: envContent?.trim() ? envContent : undefined,
				tags: tags.map((tag) => tag.name),
				tagColors: Object.fromEntries(tags.map((tag) => [tag.name, tag.color])),
				directory: directory || undefined
			})
		);
		form.append('manifest', JSON.stringify({ fileChanges }));
		for (const file of uploads) form.append('files', file, file.name);
		return this.handleResponse(this.api.post(`/agents/${environmentId}/projects`, form));
	}

	async checkUpdates(projectId: string, environmentId: string): Promise<ProjectUpdateInfo> {
		return this.handleResponse(
			this.api.post(`/agents/${environmentId}/updater/projects/${encodeURIComponent(projectId)}/check`, {})
		);
	}

	async getProjectForEnvironment(environmentId: string, projectId: string): Promise<Project> {
		const basePath = `/agents/${environmentId}/projects/${encodeURIComponent(projectId)}`;
		const [summary, compose, runtime, updates] = await Promise.all([
			this.getProjectSection(basePath),
			this.getProjectSection(`${basePath}/compose`),
			this.getProjectSection(`${basePath}/runtime`),
			this.getProjectSection(`${basePath}/updates`)
		]);

		const project = { ...summary, ...compose, ...runtime };

		return {
			...project,
			urls: project.urls?.map((entry: ProjectURL | string) => (typeof entry === 'string' ? { url: entry } : entry)),
			updateInfo: updates.updateInfo ?? compose.updateInfo ?? summary.updateInfo
		};
	}

	private async getProjectSection(path: string): Promise<Project> {
		const response = await this.handleResponse<{ project?: Project; success?: boolean } | Project>(
			this.api.get(path, { cache: 'no-store' })
		);
		return 'project' in response && response.project ? response.project : (response as Project);
	}

	private async readProjectStream(
		body: ReadableStream<Uint8Array>,
		onLine: ((data: unknown) => void) | undefined,
		streamFailed: () => string
	): Promise<void> {
		await readNdjsonStream(
			body,
			(frame: OperationStreamFrame) => {
				if (frame?.error) {
					throw new Error(typeof frame.error === 'string' ? frame.error : frame.error.message || streamFailed());
				}
				// The terminal frame marks success; don't wait on the network EOF.
				return frame?.done === true;
			},
			onLine
		);
	}

	private async postProjectStream(
		url: string,
		body: unknown,
		onLine: ((data: unknown) => void) | undefined,
		messages: { startFailed: (status: string) => string; streamFailed: () => string }
	): Promise<void> {
		const res = await fetch(url, {
			method: 'POST',
			headers: {
				'Content-Type': 'application/json'
			},
			body: JSON.stringify(body),
			signal: withSessionSignal()
		});
		if (!res.ok || !res.body) {
			throw new Error(messages.startFailed(String(res.status)));
		}

		await this.readProjectStream(res.body, onLine, messages.streamFailed);
	}

	async getProjectStatusCountsForEnvironment(
		environmentId: string,
		config?: APIRequestConfig
	): Promise<ProjectStatusCounts> {
		const res = await this.api.get<{ data: ProjectStatusCounts }>(`/agents/${environmentId}/projects/counts`, config);
		return res.data.data;
	}

	async getProjectDirectories(
		environmentId: string,
		view: 'projects' | 'settings'
	): Promise<ProjectsDirectoryStatus[]> {
		return this.handleResponse(this.api.get(`/agents/${environmentId}/projects/directories`, { params: { view } }));
	}

	async getProjectTagsForEnvironment(environmentId: string, config?: APIRequestConfig): Promise<ProjectTagOption[]> {
		return this.handleResponse(this.api.get(`/agents/${environmentId}/projects/tags`, config));
	}

	async updateProjectTag(
		projectId: string,
		name: string,
		attached: boolean,
		color: ProjectTag['color'] | undefined,
		environmentId: string
	): Promise<{ tags: ProjectTag[]; activityId?: string }> {
		return this.handleResponse(
			this.api.patch(`/agents/${environmentId}/projects/${encodeURIComponent(projectId)}/tags`, {
				name,
				attached,
				color
			})
		);
	}

	async updateProject(projectId: string, project: ProjectEdit, environmentId: string): Promise<Project> {
		return this.handleResponse(
			this.api.patch(`/agents/${environmentId}/projects/${encodeURIComponent(projectId)}`, project)
		);
	}

	async restartProject(
		projectId: string,
		services: string[] | undefined,
		environmentId: string
	): Promise<MessageResponse> {
		const params = new URLSearchParams({ action: 'restart' });
		for (const service of services ?? []) {
			params.append('services', service);
		}
		return this.handleResponse(
			this.api.post(`/agents/${environmentId}/projects/${encodeURIComponent(projectId)}`, undefined, { params })
		);
	}

	async archiveProject(projectId: string, environmentId: string): Promise<void> {
		await this.handleResponse(
			this.api.post(`/agents/${environmentId}/projects/${encodeURIComponent(projectId)}`, undefined, {
				params: { action: 'archive' }
			})
		);
	}

	async unarchiveProject(projectId: string, environmentId: string): Promise<void> {
		await this.handleResponse(
			this.api.post(`/agents/${environmentId}/projects/${encodeURIComponent(projectId)}`, undefined, {
				params: { action: 'unarchive' }
			})
		);
	}

	async pullProjectImages(projectId: string, onLine: (data: unknown) => void, environmentId: string): Promise<void> {
		const url = `/api/agents/${environmentId}/projects/${encodeURIComponent(projectId)}/deploy?action=pull`;

		const res = await fetch(url, { method: 'POST', signal: withSessionSignal() });
		if (!res.ok || !res.body) {
			throw new Error(`Failed to start project image pull (${res.status})`);
		}

		await this.readProjectStream(res.body, onLine, () => m.images_pull_failed());
	}

	async runProjectJob(
		projectId: string,
		jobName: string,
		onLine: (data: unknown) => void,
		environmentId: string
	): Promise<void> {
		const url = `/api/agents/${environmentId}/projects/${projectId}/jobs/${encodeURIComponent(jobName)}/run`;

		const res = await fetch(url, { method: 'POST', signal: withSessionSignal() });
		if (!res.ok || !res.body) {
			throw new Error(m.failed_to_start_job_run({ status: String(res.status) }));
		}

		await this.readProjectStream(res.body, onLine, () => m.job_run_failed());
	}

	async buildProjectImages(
		projectId: string,
		options: { services?: string[]; provider?: 'local' | 'depot'; push?: boolean; load?: boolean } | undefined,
		onLine: ((data: unknown) => void) | undefined,
		environmentId: string
	): Promise<void> {
		const url = `/api/agents/${environmentId}/projects/${projectId}/build`;

		await this.postProjectStream(url, options || {}, onLine, {
			startFailed: (status) => `Failed to start project build (${status})`,
			streamFailed: () => m.build_failed()
		});
	}

	async preflightTransfer(
		projectId: string,
		request: ProjectTransferRequest,
		environmentId: string
	): Promise<ProjectTransferPreflight> {
		return this.handleResponse(
			this.api.post(`/agents/${environmentId}/projects/${projectId}/transfer/preflight`, request)
		);
	}

	async startTransfer(
		projectId: string,
		request: ProjectTransferRequest,
		environmentId: string
	): Promise<ProjectTransferStarted> {
		return this.handleResponse(this.api.post(`/agents/${environmentId}/projects/${projectId}/transfer`, request));
	}

	async createTransferResource(
		projectId: string,
		resource: ProjectTransferResource,
		environmentId: string
	): Promise<void> {
		await this.handleResponse(
			this.api.post(`/agents/${environmentId}/projects/${projectId}/transfer/resources`, resource)
		);
	}

	async getExportOptions(projectId: string, environmentId: string): Promise<ProjectExportOptions> {
		return this.handleResponse(this.api.get(`/agents/${environmentId}/projects/${projectId}/export`));
	}

	async getBackupOptions(projectId: string, environmentId: string): Promise<ProjectExportOptions> {
		return this.handleResponse(this.api.get(`/agents/${environmentId}/projects/${projectId}/backup-options`));
	}

	async listRevisions(environmentId: string, projectId: string, page: number): Promise<PaginatedProjectRevision> {
		const res = await this.api.get<PaginatedProjectRevision>(
			`/agents/${environmentId}/projects/${projectId}/revisions`,
			{
				params: transformPaginationParams({ pagination: { page, limit: 10 } })
			}
		);
		return res.data;
	}

	async getRevision(environmentId: string, projectId: string, revisionId: string): Promise<ProjectRevisionDetail> {
		return this.handleResponse(this.api.get(`/agents/${environmentId}/projects/${projectId}/revisions/${revisionId}`));
	}

	async listBackups(
		projectId: string,
		options: SearchPaginationSortRequest | undefined,
		environmentId: string
	): Promise<PaginatedProjectBackup> {
		const res = await this.api.get<PaginatedProjectBackup>(`/agents/${environmentId}/projects/${projectId}/backups`, {
			params: transformPaginationParams(options)
		});
		return res.data;
	}

	async getBackup(projectId: string, backupId: string, environmentId: string): Promise<ProjectBackup> {
		return this.handleResponse(this.api.get(`/agents/${environmentId}/projects/${projectId}/backups/${backupId}`));
	}

	async createBackup(
		projectId: string,
		request: CreateProjectBackupRequest,
		environmentId: string
	): Promise<ProjectBackup> {
		return this.handleResponse(this.api.post(`/agents/${environmentId}/projects/${projectId}/backups`, request));
	}

	async getBackupPolicies(projectId: string, environmentId: string): Promise<ProjectBackupPolicyCollection> {
		return this.handleResponse(this.api.get(`/agents/${environmentId}/projects/${projectId}/backups/policies`));
	}

	async updateBackupPolicies(
		projectId: string,
		policies: UpdateProjectBackupPolicy[],
		environmentId: string
	): Promise<ProjectBackupPolicyCollection> {
		return this.handleResponse(
			this.api.put(`/agents/${environmentId}/projects/${projectId}/backups/policies`, { policies })
		);
	}

	async deleteBackup(projectId: string, backupId: string, environmentId: string): Promise<MessageResponse> {
		return this.handleResponse(this.api.delete(`/agents/${environmentId}/projects/${projectId}/backups/${backupId}`));
	}

	async restoreBackup(
		projectId: string,
		backupId: string,
		request: RestoreProjectBackupRequest,
		environmentId: string
	): Promise<MessageResponse> {
		return this.handleResponse(
			this.api.post(`/agents/${environmentId}/projects/${projectId}/backups/${backupId}/restore`, request)
		);
	}

	async restoreBackupAsNew(
		projectId: string,
		backupId: string,
		request: RestoreProjectBackupAsNewRequest,
		environmentId: string
	): Promise<Project> {
		return this.handleResponse(
			this.api.post(`/agents/${environmentId}/projects/${projectId}/backups/${backupId}/restore-as-new`, request)
		);
	}

	async exportProject(projectId: string, request: ExportProjectArchive, environmentId: string): Promise<void> {
		const session = await this.handleResponse<UploadSession>(
			this.api.post(`/agents/${environmentId}/projects/${projectId}/export`, request)
		);
		downloadFromUrl(
			`${this.api.defaults.baseURL}/agents/${environmentId}/uploads/${session.kind}/${session.id}/download`,
			session.filename
		);
	}

	async importProject(
		file: File,
		request: Omit<ImportProjectArchive, 'uploadId'>,
		environmentId: string,
		onProgress?: UploadProgressCallback
	): Promise<Project> {
		const uploadId = await uploadService.uploadFile(environmentId, 'project-archive', file, onProgress);
		const result = await tryCatch(
			this.handleResponse<Project>(this.api.post(`/agents/${environmentId}/projects/import`, { ...request, uploadId }))
		);
		if (result.error === null) return result.data;
		await tryCatch(uploadService.deleteSession(environmentId, 'project-archive', uploadId));
		throw result.error;
	}

	async destroyProject(projectName: string, removeVolumes = false, environmentId: string): Promise<void> {
		await this.handleResponse(
			this.api.delete(`/agents/${environmentId}/projects/${encodeURIComponent(projectName)}`, {
				data: {
					removeVolumes
				}
			})
		);
	}
}

export const projectService = new ProjectService();
