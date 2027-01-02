import type {
	BuildRequest,
	ContainerRegistryCredential,
	DecidePatchDeploymentAction,
	ImageAttestationList,
	ImageBuildRecord,
	ImageDetailSummary,
	ImageHistoryItem,
	ImageListResponse,
	ImageLoadResult,
	ImagePruneReport,
	ImageReleaseNotes,
	ImageSearchResult,
	ImageTagRequest,
	ImageUpdateResponse,
	ImageUpdateSkipRequest,
	ImageUsageCounts,
	MessageResponse,
	PaginatedImageBuildRecord,
	PaginatedPatchTarget,
	PatchDeployment,
	PatchOptions,
	PatchRecord,
	PruneImagesOptions,
	UpdaterOptions,
	UpdaterOverview,
	UpdaterResult
} from '@getarcaneapp/types';

import { m } from '#lib/paraglide/messages.js';
import type { ImageAttestationRequestOptions, ImagePullResult } from '#lib/types/ui/image.js';
import type { SearchPaginationSortRequest } from '#lib/types/ui/pagination.js';
import type { OperationStreamFrame } from '#lib/types/ui/stream.js';
import type { UploadProgressCallback } from '#lib/types/ui/upload.js';
import { readNdjsonStream } from '#lib/utils/streaming.js';
import { transformPaginationParams } from '#lib/utils/tables.js';
import { tryCatch } from '#lib/utils/try-catch.js';

import BaseAPIService, {
	type APIRequestConfig,
	extractServerMessage,
	isSessionCancelledError,
	withSessionSignal
} from './api-service';
import { uploadService } from './upload-service';

class ImageService extends BaseAPIService {
	async getImagesForEnvironment(
		environmentId: string,
		options?: SearchPaginationSortRequest,
		config?: APIRequestConfig
	): Promise<ImageListResponse> {
		const params = transformPaginationParams(options);
		const res = await this.api.get<ImageListResponse>(`/agents/${environmentId}/images`, { ...config, params });
		return res.data;
	}

	async getImageUsageCountsForEnvironment(environmentId: string, config?: APIRequestConfig): Promise<ImageUsageCounts> {
		const res = await this.api.get<{ data: ImageUsageCounts }>(`/agents/${environmentId}/images/counts`, config);
		return res.data.data;
	}

	async getImageForEnvironment(environmentId: string, imageId: string): Promise<ImageDetailSummary> {
		return this.handleResponse(this.api.get(`/agents/${environmentId}/images/${imageId}`));
	}

	async getImageAttestationsForEnvironment(
		environmentId: string,
		imageId: string,
		options?: ImageAttestationRequestOptions
	): Promise<ImageAttestationList> {
		const params: Record<string, string> = {};
		if (options?.platform) params['platform'] = options.platform;
		if (options?.predicateType) params['predicateType'] = options.predicateType;
		if (options?.statement) params['statement'] = 'true';

		return this.handleResponse(
			this.api.get(`/agents/${environmentId}/images/${imageId}/attestations`, {
				params
			})
		);
	}

	async getImageReleaseNotes(
		environmentId: string,
		imageRef: string,
		options?: { version?: string; digest?: string }
	): Promise<ImageReleaseNotes> {
		const params: Record<string, string> = { imageRef };
		if (options?.version) params['version'] = options.version;
		if (options?.digest) params['digest'] = options.digest;

		return this.handleResponse(this.api.get(`/agents/${environmentId}/images/updates/releasenotes`, { params }));
	}

	async tagImage(imageId: string, request: ImageTagRequest, environmentId: string): Promise<MessageResponse> {
		return this.handleResponse(
			this.api.post(`/agents/${environmentId}/images/${encodeURIComponent(imageId)}/tag`, request)
		);
	}

	async untagImage(imageId: string, reference: string, environmentId: string): Promise<MessageResponse> {
		return this.handleResponse(
			this.api.delete(`/agents/${environmentId}/images/${encodeURIComponent(imageId)}/tag`, { params: { reference } })
		);
	}

	async getImageHistory(imageId: string, environmentId: string): Promise<ImageHistoryItem[]> {
		return this.handleResponse(this.api.get(`/agents/${environmentId}/images/${encodeURIComponent(imageId)}/history`));
	}

	async searchImages(term: string, environmentId: string): Promise<ImageSearchResult[]> {
		return this.handleResponse(this.api.get(`/agents/${environmentId}/images/search`, { params: { term } }));
	}

	async getImageExportUrl(imageId: string, environmentId: string): Promise<string> {
		return `/api/agents/${environmentId}/images/${encodeURIComponent(imageId)}/export`;
	}

	private async readPullStream(
		imageName: string,
		onLine: ((data: unknown) => void) | undefined,
		environmentId: string
	): Promise<ImagePullResult> {
		const body = await this.postStream(
			`/api/agents/${environmentId}/images/pull`,
			{ imageName },
			(status) => `${m.images_pull_server_error()}: HTTP ${status}`
		);
		await readNdjsonStream(body, (parsed: OperationStreamFrame) => {
			onLine?.(parsed);
			if (parsed?.error) {
				throw new Error(
					typeof parsed.error === 'string' ? parsed.error : parsed.error.message || m.images_pull_stream_failed()
				);
			}
			// The terminal frame marks success; don't wait on the network EOF.
			return parsed?.done === true;
		});
		return { success: true, imageName };
	}

	async pullImageStream(
		imageName: string,
		onLine: ((data: unknown) => void) | undefined,
		environmentId: string
	): Promise<ImagePullResult> {
		const pulled = await tryCatch(this.readPullStream(imageName, onLine, environmentId));
		if (pulled.error !== null) {
			const error = pulled.error;
			if (isSessionCancelledError(error)) {
				return { success: false, imageName, cancelled: true };
			}
			return {
				success: false,
				imageName,
				error: error instanceof Error ? error.message : m.images_pull_stream_failed()
			};
		}
		return pulled.data;
	}

	async buildImageStream(
		request: BuildRequest,
		environmentId: string,
		onLine: (line: string) => boolean
	): Promise<void> {
		const body = await this.postStream(`/api/agents/${environmentId}/images/build`, request, (status) =>
			m.build_request_failed_http({ status })
		);
		const reader = body.getReader();
		const decoder = new TextDecoder();
		let buffer = '';
		let streamComplete = false;

		while (!streamComplete) {
			const { done, value } = await reader.read();
			if (done) {
				break;
			}

			buffer += decoder.decode(value, { stream: true });
			const lines = buffer.split('\n');
			buffer = lines.pop() || '';

			streamComplete = lines.some(onLine);
		}
		if (streamComplete) {
			await tryCatch(reader.cancel());
		}
	}

	private async postStream(
		url: string,
		body: unknown,
		failedMessage: (status: number) => string
	): Promise<ReadableStream<Uint8Array>> {
		const response = await fetch(url, {
			method: 'POST',
			headers: { 'Content-Type': 'application/json' },
			body: JSON.stringify(body),
			signal: withSessionSignal()
		});
		if (response.ok && response.body) {
			return response.body;
		}
		const errorBody = await tryCatch(response.json());
		throw new Error(extractServerMessage(errorBody.data, true) ?? failedMessage(response.status));
	}

	async pullImage(
		imageName: string,
		tag: string = 'latest',
		auth: ContainerRegistryCredential | undefined,
		environmentId: string
	): Promise<string> {
		return this.handleResponse(this.api.post(`/agents/${environmentId}/images/pull`, { imageName, tag, auth }));
	}

	async deleteImage(
		imageId: string,
		options: { force?: boolean; noprune?: boolean } | undefined,
		environmentId: string
	): Promise<MessageResponse> {
		return this.handleResponse(this.api.delete(`/agents/${environmentId}/images/${imageId}`, { params: options }));
	}

	async pruneImages(
		options: PruneImagesOptions,
		environmentId: string,
		config?: APIRequestConfig
	): Promise<ImagePruneReport> {
		return this.handleResponse(this.api.post(`/agents/${environmentId}/images/prune`, options, config));
	}

	async listPatchDeployments(environmentId: string): Promise<PatchDeployment[]> {
		return this.handleResponse(this.api.get(`/agents/${environmentId}/updater/patches`));
	}

	async decidePatchDeployment(
		environmentId: string,
		deploymentId: string,
		action: DecidePatchDeploymentAction
	): Promise<void> {
		await this.api.post(`/agents/${environmentId}/updater/patches/${encodeURIComponent(deploymentId)}`, undefined, {
			params: { action },
			timeout: 300_000
		});
	}

	async patchImage(imageId: string, options: PatchOptions | undefined, environmentId: string): Promise<PatchRecord> {
		return this.handleResponse(
			this.api.post(`/agents/${environmentId}/images/${encodeURIComponent(imageId)}/patch`, options ?? {})
		);
	}

	async listPatchTargets(
		options: SearchPaginationSortRequest | undefined,
		environmentId: string,
		config?: APIRequestConfig
	): Promise<PaginatedPatchTarget> {
		const params = transformPaginationParams(options);
		const res = await this.api.get<PaginatedPatchTarget>(`/agents/${environmentId}/images/patches/targets`, {
			...config,
			params
		});
		return res.data;
	}

	async checkImageUpdateByID(imageId: string, environmentId: string): Promise<ImageUpdateResponse> {
		return this.handleResponse(this.api.post(`/agents/${environmentId}/images/updates/check/${imageId}`, {}));
	}

	async checkAllImages(environmentId: string, config?: APIRequestConfig): Promise<Record<string, ImageUpdateResponse>> {
		return this.handleResponse(
			this.api.post(`/agents/${environmentId}/images/updates/check`, {}, { ...config, params: { action: 'all' } })
		);
	}

	async checkMultipleImages(imageRefs: string[], environmentId: string): Promise<Record<string, ImageUpdateResponse>> {
		return this.handleResponse(
			this.api.post(`/agents/${environmentId}/images/updates/check`, { imageRefs }, { params: { action: 'batch' } })
		);
	}

	async skipImageUpdate(request: ImageUpdateSkipRequest, environmentId: string): Promise<void> {
		await this.api.put(`/agents/${environmentId}/images/updates/skip`, request);
	}

	async runAutoUpdate(
		options: UpdaterOptions | undefined,
		environmentId: string,
		config?: APIRequestConfig
	): Promise<UpdaterResult> {
		return this.handleResponse(this.api.post(`/agents/${environmentId}/updater/run`, options, config));
	}

	async getUpdaterOverview(environmentId: string, days: number, config?: APIRequestConfig): Promise<UpdaterOverview> {
		return this.handleResponse(
			this.api.get(`/agents/${environmentId}/updater/overview`, { ...config, params: { days } })
		);
	}

	async uploadImage(file: File, environmentId: string, onProgress?: UploadProgressCallback): Promise<ImageLoadResult> {
		const uploadId = await uploadService.uploadFile(environmentId, 'image', file, onProgress);
		return this.handleResponse(this.api.post(`/agents/${environmentId}/images/upload`, { uploadId }));
	}

	async getImageBuilds(
		options: SearchPaginationSortRequest | undefined,
		environmentId: string,
		config?: APIRequestConfig
	): Promise<PaginatedImageBuildRecord> {
		const params = transformPaginationParams(options);
		const res = await this.api.get<PaginatedImageBuildRecord>(`/agents/${environmentId}/images/builds`, {
			...config,
			params
		});
		return res.data;
	}

	async getImageBuild(buildId: string, environmentId: string): Promise<ImageBuildRecord> {
		return this.handleResponse(this.api.get(`/agents/${environmentId}/images/builds/${buildId}`));
	}
}

export const imageService = new ImageService();
