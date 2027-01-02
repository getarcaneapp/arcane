import { test, expect, type Page, type Locator } from '../fixtures/test.fixture';
import { ImageSummary, type ImageUpdateInfo, type ImageUpdateSummary } from '../types/image.type';
import {
	fetchImageCountsWithRetry,
	fetchImagesWithRetry,
	readApiData,
	readList,
	waitForActivity
} from '../utils/fetch.util';
import { patchUserPreferences, waitForDialogReady } from '../utils/playwright.util';
import { openRowActionsMenu, ROW_ACTIONS_TRIGGER_NAME } from '../utils/table-actions.util';

test.describe('Management', () => {
	const ROUTES = {
		page: '/images',
		apiImages: '/api/agents/0/images'
	};

	async function navigateToImages(page: Page) {
		await patchUserPreferences(page, { tablePreferences: { 'arcane-image-table': {} } });
		await page.goto(ROUTES.page);
		await page.waitForLoadState('load');
	}

	function getImageRows(page: Page) {
		return page.getByRole('row').filter({ has: page.getByRole('checkbox', { name: 'Select row', exact: true }) });
	}

	async function mockImageDeleteFlow(page: Page, failFirst = false) {
		const state = {
			deleteRequestCount: 0,
			imageListRequestCount: 0,
			usageCountRequestCount: 0,
			inFlight: 0,
			maxInFlight: 0,
			deletedIds: new Set<string>()
		};

		await page.route('**/api/agents/0/images**', async (route) => {
			const request = route.request();
			const url = new URL(request.url());

			if (request.method() === 'DELETE' && url.pathname.startsWith(`${ROUTES.apiImages}/`)) {
				state.deleteRequestCount += 1;
				state.inFlight += 1;
				state.maxInFlight = Math.max(state.maxInFlight, state.inFlight);
				const imageId = decodeURIComponent(url.pathname.slice(`${ROUTES.apiImages}/`.length));
				const shouldFail = failFirst && state.deleteRequestCount === 1;

				await new Promise((resolve) => setTimeout(resolve, 50));
				state.inFlight -= 1;
				if (!shouldFail) state.deletedIds.add(imageId);

				await route.fulfill({
					status: shouldFail ? 500 : 200,
					contentType: 'application/json',
					body: JSON.stringify(
						shouldFail
							? { success: false, message: 'mock delete failure' }
							: { success: true, data: { message: 'Image removed successfully' } }
					)
				});
				return;
			}

			if (request.method() === 'GET' && url.pathname === ROUTES.apiImages) {
				state.imageListRequestCount += 1;
				const response = await route.fetch();
				const body = await response.json();
				if (Array.isArray(body?.data)) {
					body.data = body.data.filter((image: { id: string }) => !state.deletedIds.has(image.id));
					if (body.pagination?.totalItems !== undefined) {
						body.pagination.totalItems = Math.max(0, Number(body.pagination.totalItems) - state.deletedIds.size);
					}
				}
				await route.fulfill({ response, body: JSON.stringify(body) });
				return;
			}

			if (request.method() === 'GET' && url.pathname === `${ROUTES.apiImages}/counts`) {
				state.usageCountRequestCount += 1;
			}

			await route.continue();
		});

		return state;
	}

	async function fetchAllImagesForUsage(page: Page): Promise<Record<string, unknown>[]> {
		const limit = 200;
		let start = 0;
		const all: Record<string, unknown>[] = [];

		while (true) {
			const { data, pagination } = await readList<Record<string, unknown>>(
				await page.request.get(`${ROUTES.apiImages}?start=${start}&limit=${limit}`),
				'List images for usage'
			);
			all.push(...data);
			expect(pagination?.totalItems, 'Image list must include a total').toBeDefined();
			const totalItems = pagination!.totalItems!;
			if (data.length === 0 || all.length >= totalItems) {
				break;
			}

			start += limit;
		}

		return all;
	}

	async function mockPinnedImageFlow(page: Page, repoTags: string[] = []) {
		const digest = `sha256:${'8c8ff37a'.padEnd(64, '0')}`;
		const alternateDigest = `sha256:${'9d9aa48b'.padEnd(64, '1')}`;
		const repository = 'registry.example.com:5000/team/syncthing';
		const pinnedReference = `${repository}:2.1.3@${digest}`;
		const alternateReference = `${repository}:stable@${alternateDigest}`;
		const imageId = `sha256:${'abc123'.padEnd(64, '0')}`;
		const image = {
			id: imageId,
			repoTags,
			repoDigests: [`${repository}@${digest}`],
			pinnedReferences: [pinnedReference, alternateReference],
			created: 1_725_000_000,
			size: 123_456,
			virtualSize: 123_456,
			labels: null,
			inUse: true,
			usedBy: [{ type: 'container', name: 'syncthing', id: 'container-syncthing' }],
			repo: repository,
			tag: '<none>'
		};

		await page.route('**/api/agents/0/images**', async (route) => {
			const request = route.request();
			const url = new URL(request.url());
			if (request.method() !== 'GET') {
				await route.continue();
				return;
			}

			if (url.pathname === ROUTES.apiImages) {
				await route.fulfill({
					status: 200,
					contentType: 'application/json',
					body: JSON.stringify({
						success: true,
						data: [image],
						pagination: {
							totalPages: 1,
							totalItems: 1,
							currentPage: 1,
							itemsPerPage: 20,
							grandTotalItems: 1
						}
					})
				});
				return;
			}

			if (url.pathname === `${ROUTES.apiImages}/counts`) {
				await route.fulfill({
					status: 200,
					contentType: 'application/json',
					body: JSON.stringify({
						success: true,
						data: { imagesInuse: 1, imagesUnused: 0, totalImages: 1, totalImageSize: image.size }
					})
				});
				return;
			}

			if (decodeURIComponent(url.pathname) === `${ROUTES.apiImages}/${imageId}`) {
				await route.fulfill({
					status: 200,
					contentType: 'application/json',
					body: JSON.stringify({
						success: true,
						data: {
							...image,
							created: '2026-09-04T00:00:00Z',
							comment: '',
							author: '',
							config: {},
							architecture: 'amd64',
							os: 'linux',
							graphDriver: { data: null, name: 'overlay2' },
							rootFs: { type: 'layers', layers: [] },
							metadata: { lastTagTime: '' },
							descriptor: { mediaType: '', digest, size: image.size }
						}
					})
				});
				return;
			}

			await route.continue();
		});

		return { imageId, repository, digest, alternateDigest, pinnedReference, alternateReference };
	}

	let realImages: ImageSummary[] = [];

	test.beforeEach(async ({ page }) => {
		realImages = await fetchImagesWithRetry(page);
	});

	test.describe('Images Page', () => {
		test('should display stats cards with correct counts and size', async ({ page }) => {
			const imageCounts = await fetchImageCountsWithRetry(page);
			await navigateToImages(page);

			await expect(page.getByText(`${imageCounts.totalImages} Total Images`)).toBeVisible();
			await expect(page.getByText('Total Size', { exact: true })).toBeVisible();
		});

		test('should align /images/counts with usage derived from /images list', async ({ page }) => {
			await navigateToImages(page);

			await expect
				.poll(
					async () => {
						const [allImages, counts] = await Promise.all([
							fetchAllImagesForUsage(page),
							fetchImageCountsWithRetry(page)
						]);
						const derivedInUse = allImages.filter((image) => !!image.inUse).length;
						return {
							totalDifference: counts.totalImages - allImages.length,
							inUseDifference: counts.imagesInuse - derivedInUse,
							unusedDifference: counts.imagesUnused - (allImages.length - derivedInUse)
						};
					},
					{
						message: 'Expected image usage counts and the image list to describe the same Docker state',
						timeout: 30_000,
						intervals: [500, 1_000, 2_000]
					}
				)
				.toEqual({ totalDifference: 0, inUseDifference: 0, unusedDifference: 0 });
		});

		test('should display full pinned references without enabling tag actions', async ({ page }) => {
			const { imageId, repository, digest, alternateDigest, pinnedReference, alternateReference } =
				await mockPinnedImageFlow(page);
			await navigateToImages(page);

			const row = page.getByRole('row').filter({
				has: page.getByRole('link', { name: repository, exact: true })
			});
			await expect(row.getByText('2.1.3', { exact: true })).toBeVisible();
			await expect(row.getByText(digest, { exact: true })).toBeVisible();
			await expect(row.getByText('stable', { exact: true })).toBeVisible();
			await expect(row.getByText(alternateDigest, { exact: true })).toBeVisible();

			const menu = await openRowActionsMenu(page, row);
			await expect(menu.getByRole('menuitem', { name: 'Pull', exact: true })).toBeDisabled();
			await expect(menu.getByRole('menuitem', { name: 'Patch', exact: true })).toBeDisabled();
			await page.keyboard.press('Escape');

			await row.getByRole('link', { name: repository, exact: true }).click();
			await expect.poll(() => decodeURIComponent(new URL(page.url()).pathname)).toBe(`/images/${imageId}`);
			await expect(page.getByRole('heading', { name: pinnedReference, exact: true })).toBeVisible();
			await expect(page.getByText('Pinned References', { exact: true })).toBeVisible();
			await expect(page.getByText(pinnedReference, { exact: true }).last()).toBeVisible();
			await expect(page.getByText(alternateReference, { exact: true }).last()).toBeVisible();
			await expect(page.getByRole('button', { name: 'Patch', exact: true })).toHaveCount(0);
		});

		test('shows affected projects and Swarm stacks grouped by the image ID in the Overview', async ({ page }) => {
			const imageTag = 'syncthing:stable';
			const { imageId } = await mockPinnedImageFlow(page, [imageTag]);
			const container = (id: string, state: string, labels: Record<string, string>, usedImageId = imageId) => ({
				id: `container-${id}`,
				names: [id],
				image: imageTag,
				imageId: usedImageId,
				state,
				labels
			});
			const composeLabels = { 'com.docker.compose.project': 'media-app' };
			const matchingContainers = [
				container('media-web', 'running', composeLabels),
				container('media-worker', 'exited', {
					...composeLabels,
					'com.getarcaneapp.arcane.hidden': 'true'
				}),
				container('swarm-web', 'running', { 'com.docker.stack.namespace': 'media-app' }),
				container('retired-worker', 'exited', { 'com.docker.stack.namespace': 'retired-stack' }),
				container('custom-worker', 'running', { 'com.docker.compose.project': 'custom-project' }),
				container('one-off-worker', 'running', {
					'com.docker.compose.project': 'shared-project',
					'com.docker.compose.oneoff': 'True'
				}),
				container('external-worker', 'running', {
					'com.docker.compose.project': 'external-project'
				})
			];
			const firstPage = [
				container('old-media-worker', 'running', composeLabels, `sha256:${'1'.repeat(64)}`),
				container('standalone-worker', 'running', {}),
				...Array.from({ length: 18 }, (_, index) => container(`standalone-${index}`, 'running', {}))
			];
			await page.route(/\/api\/agents\/0\/containers(?:\?.*)?$/, async (route) => {
				const params = new URL(route.request().url()).searchParams;
				const containers = params.get('limit') === '-1' ? [...firstPage, ...matchingContainers] : firstPage;
				const data =
					params.get('includeHidden') === 'true'
						? containers
						: containers.filter(({ labels }) => labels['com.getarcaneapp.arcane.hidden'] !== 'true');
				await route.fulfill({ json: { data } });
			});
			await page.route(/\/api\/agents\/0\/projects(?:\?.*)?$/, (route) => {
				const includeArchived = new URL(route.request().url()).searchParams.get('archived') === 'all';
				return route.fulfill({
					json: {
						data: includeArchived
							? [
									{
										id: 'registered-project-id',
										name: 'Media Project',
										composeName: 'media-app',
										isArchived: true
									},
									{
										id: 'custom-project-id',
										name: 'Custom Project',
										composeName: 'configured-project',
										runtimeServices: [{ containerId: 'container-custom-worker' }]
									},
									{ id: 'shared-first', name: 'First Project', composeName: 'shared-project' },
									{ id: 'shared-second', name: 'Second Project', composeName: 'shared-project' }
								]
							: []
					}
				});
			});
			await page.route('**/api/agents/0/swarm/status', (route) =>
				route.fulfill({
					json: { success: true, data: { enabled: true, clusterId: 'test-cluster' } }
				})
			);
			await page.route(/\/api\/agents\/0\/swarm\/stacks(?:\?.*)?$/, (route) =>
				route.fulfill({ json: { data: [{ name: 'media-app' }] } })
			);

			await page.goto(`/images/${imageId}?env=0`);
			const usage = page.getByRole('region', { name: 'Affected Projects and Swarm Stacks' });
			const media = usage.getByRole('group', { name: 'media-app (Compose)' });
			await expect(media.getByRole('link', { name: 'media-app' })).toHaveAttribute(
				'href',
				'/projects/registered-project-id?env=0'
			);
			await expect(media.getByRole('columnheader', { name: 'Container', exact: true })).toBeVisible();
			await expect(media.getByRole('columnheader', { name: 'Status', exact: true })).toBeVisible();
			const web = media.getByRole('row', { name: 'media-web Running' });
			const worker = media.getByRole('row', { name: 'media-worker Exited' });
			await expect(web.getByText('Running', { exact: true })).toBeVisible();
			await expect(web.getByRole('link', { name: 'media-web', exact: true })).toHaveAttribute(
				'href',
				'/containers/container-media-web?env=0'
			);
			await expect(worker.getByText('Exited', { exact: true })).toBeVisible();
			const swarm = usage.getByRole('group', { name: 'media-app (Swarm)' });
			await expect(swarm.getByRole('link', { name: 'media-app' })).toHaveAttribute(
				'href',
				'/swarm/stacks/media-app?env=0'
			);
			await expect(swarm.getByRole('link', { name: 'swarm-web' })).toBeVisible();
			const retired = usage.getByRole('group', { name: 'retired-stack (Swarm)' });
			await expect(retired.getByRole('heading', { name: 'retired-stack' })).toBeVisible();
			await expect(retired.getByRole('link', { name: 'retired-stack', exact: true })).toHaveCount(0);
			const custom = usage.getByRole('group', { name: 'custom-project (Compose)' });
			await expect(custom.getByRole('link', { name: 'custom-project', exact: true })).toHaveAttribute(
				'href',
				'/projects/custom-project-id?env=0'
			);
			const external = usage.getByRole('group', { name: 'external-project (Compose)' });
			await expect(external.getByText('Not registered in Arcane')).toBeVisible();
			const shared = usage.getByRole('group', { name: 'shared-project (Compose)' });
			await expect(shared.getByRole('link', { name: 'one-off-worker' })).toBeVisible();
			await expect(shared.getByRole('link', { name: 'shared-project', exact: true })).toHaveCount(0);
			await expect(shared.getByText('Not registered in Arcane')).toHaveCount(0);
			await expect(external.getByRole('link', { name: 'external-project', exact: true })).toHaveCount(0);
			await expect(usage.getByRole('link', { name: 'old-media-worker', exact: true })).toHaveCount(0);
			await expect(usage.getByRole('link', { name: 'standalone-worker', exact: true })).toHaveCount(0);

			await page.route('**/api/auth/bootstrap', async (route) => {
				const response = await route.fetch();
				const body = await response.json();
				await route.fulfill({
					response,
					json: {
						...body,
						data: {
							...body.data,
							user: {
								...body.data.user,
								isGlobalAdmin: false,
								permissionsByEnv: {
									'0': ['images:list', 'images:read', 'containers:list', 'projects:list']
								},
								resourcePermissionsByEnv: {
									'0': [
										{
											type: 'project',
											id: 'registered-project-id',
											permissions: ['containers:read']
										},
										{ type: 'project', id: 'custom-project-id', permissions: ['containers:read'] }
									]
								}
							}
						}
					}
				});
			});
			await page.reload();
			await expect(media.getByRole('link', { name: 'media-web', exact: true })).toHaveAttribute(
				'href',
				'/containers/container-media-web?env=0'
			);
			await expect(media.getByRole('link', { name: 'media-app', exact: true })).toHaveCount(0);
			await expect(custom.getByText('custom-worker', { exact: true })).toBeVisible();
			await expect(custom.getByRole('link', { name: 'custom-worker', exact: true })).toHaveCount(0);
		});

		test('links a worker stack through the manager that lists its task', async ({ page }) => {
			const { imageId } = await mockPinnedImageFlow(page);
			const managers = [
				{ id: 'other-manager', name: 'A Other Manager', enabled: true, status: 'offline' },
				{ id: 'own-manager', name: 'B Owning Manager', enabled: true, status: 'offline' }
			];
			await page.route('**/api/auth/bootstrap', async (route) => {
				const response = await route.fetch();
				const body = await response.json();
				await route.fulfill({
					response,
					json: {
						...body,
						data: {
							...body.data,
							environments: {
								...body.data.environments,
								data: [...body.data.environments.data.filter(({ id }: { id: string }) => id === '0'), ...managers]
							}
						}
					}
				});
			});
			await page.route('**/api/stream?*', (route) =>
				route.fulfill({ contentType: 'text/event-stream', body: ': keepalive\n\n' })
			);
			await page.route(/\/api\/agents\/[^/]+\/swarm\/status$/, (route) => {
				const scope = decodeURIComponent(new URL(route.request().url()).pathname.split('/')[3]);
				return route.fulfill({
					json: {
						data: { enabled: true },
						...(scope.includes(',') && {
							environments: managers.map((environment) => ({
								environment,
								data: { enabled: true, clusterId: environment.id }
							}))
						})
					}
				});
			});
			await page.route(/\/api\/agents\/0\/containers(?:\?.*)?$/, (route) =>
				route.fulfill({
					json: {
						data: [
							{
								id: 'worker-container',
								names: ['worker-container'],
								imageId,
								state: 'running',
								labels: {
									'com.docker.stack.namespace': 'shared-stack',
									'com.docker.swarm.task.id': 'worker-task'
								}
							}
						]
					}
				})
			);
			await page.route(/\/api\/agents\/[^/]+\/swarm\/tasks(?:\?.*)?$/, (route) =>
				route.fulfill({
					json: {
						data: [
							{ id: 'unrelated-task', environmentId: 'other-manager' },
							{ id: 'worker-task', environmentId: 'own-manager' }
						]
					}
				})
			);
			await page.route(/\/api\/agents\/(?:own|other)-manager\/swarm\/stacks(?:\?.*)?$/, (route) =>
				route.fulfill({ json: { data: [{ name: 'shared-stack' }] } })
			);

			await page.goto(`/images/${imageId}?env=0`);
			const stack = page.getByRole('group', { name: 'shared-stack (Swarm)' });
			await expect(stack.getByRole('link', { name: 'shared-stack', exact: true })).toHaveAttribute(
				'href',
				'/swarm/stacks/shared-stack?env=own-manager'
			);
			await expect(stack.getByRole('link', { name: 'worker-container', exact: true })).toHaveAttribute(
				'href',
				'/containers/worker-container?env=0'
			);
		});

		test('keeps affected projects and Swarm stacks visible when the project list is unavailable', async ({ page }) => {
			const { imageId } = await mockPinnedImageFlow(page);
			await page.route(/\/api\/agents\/0\/containers(?:\?.*)?$/, (route) =>
				route.fulfill({
					json: {
						data: [
							{
								id: 'worker',
								names: ['worker'],
								imageId,
								state: 'running',
								labels: { 'com.docker.compose.project': 'test-app' }
							},
							{
								id: 'swarm-worker',
								names: ['swarm-worker'],
								imageId,
								state: 'running',
								labels: { 'com.docker.stack.namespace': 'test-app' }
							}
						]
					}
				})
			);
			await page.route(/\/api\/agents\/0\/projects(?:\?.*)?$/, (route) =>
				route.fulfill({ status: 404, json: { message: 'Project list unavailable' } })
			);
			await page.route('**/api/agents/0/swarm/status', (route) =>
				route.fulfill({ json: { success: true, data: { enabled: true } } })
			);

			const failedLookup = page.waitForResponse(
				(response) => new URL(response.url()).pathname === '/api/agents/0/projects' && response.status() === 404
			);
			await page.goto(`/images/${imageId}?env=0`);
			await failedLookup;
			const project = page.getByRole('group', { name: 'test-app (Compose)' });
			await expect(project.getByRole('link', { name: 'worker', exact: true })).toBeVisible();
			await expect(project.getByRole('link', { name: 'test-app', exact: true })).toHaveCount(0);
			await expect(project.getByText('Not registered in Arcane')).toHaveCount(0);
			const swarm = page.getByRole('group', { name: 'test-app (Swarm)' });
			await expect(swarm.getByRole('link', { name: 'swarm-worker', exact: true })).toBeVisible();
			await expect(swarm.getByRole('link', { name: 'test-app', exact: true })).toHaveCount(0);
		});

		for (const result of [
			{ status: 200, json: { data: [] }, message: 'No projects or Swarm stacks use this image.' },
			{
				status: 500,
				json: { message: 'Container inventory unavailable' },
				message: 'Container inventory unavailable'
			}
		]) {
			test(`distinguishes image usage results for HTTP ${result.status}`, async ({ page }) => {
				const { imageId } = await mockPinnedImageFlow(page);
				await page.route(/\/api\/agents\/0\/containers(?:\?.*)?$/, (route) =>
					route.fulfill({ status: result.status, json: result.json })
				);

				const inventory = page.waitForResponse((response) => {
					const url = new URL(response.url());
					return url.pathname === '/api/agents/0/containers' && url.searchParams.get('includeHidden') === 'true';
				});
				await page.clock.install();
				await page.goto(`/images/${imageId}?env=0`);
				await inventory;
				// A 500 is shown only after the query finishes its retries.
				await expect(async () => {
					await page.clock.runFor(2_000);
					await expect(
						page.getByRole('region', { name: 'Affected Projects and Swarm Stacks' }).getByText(result.message)
					).toBeVisible({ timeout: 250 });
				}).toPass({ timeout: 10_000 });
			});
		}

		test('should navigate to image details on inspect click', async ({ page }) => {
			await navigateToImages(page);

			const firstRow = page
				.getByRole('row')
				.filter({ has: page.getByRole('button', { name: ROW_ACTIONS_TRIGGER_NAME }) })
				.first();
			const menu = await openRowActionsMenu(page, firstRow);
			await menu.getByRole('menuitem', { name: 'Inspect' }).click();
		});

		test('should pull image from dropdown menu', { timeout: 90_000 }, async ({ page }) => {
			const reference = 'public.ecr.aws/docker/library/busybox:1.37';
			const fixtures = await readList<{ id: string }>(
				await page.request.get(ROUTES.apiImages, { params: { search: reference } }),
				'Find image pull fixture'
			);
			expect(fixtures.data).toHaveLength(1);
			await navigateToImages(page);
			await page.getByPlaceholder('Search…').first().fill(fixtures.data[0].id);

			const row = page.getByRole('row').filter({ has: page.locator(`a[href^="/images/${fixtures.data[0].id}?"]`) });
			const menu = await openRowActionsMenu(page, row);
			const responsePromise = page.waitForResponse(
				(response) =>
					response.request().method() === 'POST' && new URL(response.url()).pathname === `${ROUTES.apiImages}/pull`
			);
			await menu.getByRole('menuitem', { name: 'Pull' }).click();
			const response = await responsePromise;
			expect(response.ok(), 'Pull fixture image').toBe(true);
			const frames = (await response.text())
				.trim()
				.split('\n')
				.map(
					(line) =>
						JSON.parse(line) as {
							activityId?: string;
							done?: boolean;
							error?: unknown;
						}
				);
			expect(frames.some((frame) => frame.error)).toBe(false);
			expect(frames).toContainEqual(expect.objectContaining({ done: true }));
			const activityId = frames.find((frame) => frame.activityId)?.activityId;
			expect(activityId).toBeTruthy();
			await expect(
				page
					.getByRole('region', { name: 'Notifications alt+T', exact: true })
					.getByRole('listitem')
					.filter({ hasText: `Image ${reference} pulled successfully` })
			).toBeVisible();
			await waitForActivity(page, activityId as string, 60_000);
		});

		test('should call remove API on row action remove click and confirmation', async ({ page }) => {
			expect(realImages.length, 'No images available for remove API test').toBeGreaterThan(0);
			await navigateToImages(page);

			const removableImage = realImages.find((image) => image.repo && image.repo !== '<none>');
			if (!removableImage) throw new Error('No removable images available');
			const removePath = `/api/agents/0/images/${removableImage.id}`;

			let removeRequestCount = 0;
			await page.route(
				(url) => decodeURIComponent(url.pathname) === removePath,
				async (route) => {
					if (route.request().method() !== 'DELETE') {
						await route.continue();
						return;
					}

					removeRequestCount += 1;
					await route.fulfill({
						status: 200,
						contentType: 'application/json',
						body: JSON.stringify({
							success: true,
							data: { message: 'Image removed successfully' }
						})
					});
				}
			);

			// The API list and the UI use different sorting, so the selected image may be on another page.
			const search = page.getByRole('textbox', { name: 'Search…', exact: true });
			await search.fill(removableImage.id);
			await search.press('Enter');

			const imageRow = getImageRows(page).filter({
				has: page.locator(`a[href^="/images/${removableImage.id}?"]`)
			});
			const menu = await openRowActionsMenu(page, imageRow);
			await menu.getByRole('menuitem', { name: 'Remove', exact: true }).click();

			const dialog = page.getByRole('dialog', { name: 'Remove image', exact: true });
			await expect(dialog).toBeVisible();
			await dialog.getByRole('button', { name: 'Remove', exact: true }).click();
			await expect.poll(() => removeRequestCount).toBe(1);

			await expect(
				page.getByRole('region', { name: 'Notifications alt+T', exact: true }).getByRole('listitem')
			).toBeVisible();
		});

		test('should remove selected images sequentially and refresh the list and usage counts', async ({ page }) => {
			expect(realImages.length, 'At least two images are required for bulk remove test').toBeGreaterThanOrEqual(2);
			const initialListResponse = page.waitForResponse(
				(response) => response.request().method() === 'GET' && new URL(response.url()).pathname === ROUTES.apiImages
			);
			await navigateToImages(page);
			const initialPage = await readList<ImageSummary>(await initialListResponse, 'Load initial images page');
			const initialRowCount = initialPage.data.length;

			const rows = getImageRows(page);
			await expect(rows).toHaveCount(initialRowCount);
			const mock = await mockImageDeleteFlow(page);

			await rows.nth(0).getByRole('checkbox', { name: 'Select row', exact: true }).check();
			await rows.nth(1).getByRole('checkbox', { name: 'Select row', exact: true }).check();
			await expect(page.getByRole('button', { name: 'Remove Selected (2)', exact: true })).toBeVisible();
			await page.getByRole('button', { name: 'Remove Selected (2)', exact: true }).click();

			const dialog = page.getByRole('dialog');
			await dialog.getByRole('button', { name: 'Remove', exact: true }).click();

			await expect.poll(() => mock.deleteRequestCount).toBe(2);
			expect(mock.maxInFlight).toBe(1);
			await expect(
				page
					.getByRole('region', { name: 'Notifications alt+T', exact: true })
					.getByRole('listitem')
					.filter({ hasText: '2 images removed successfully' })
			).toBeVisible();
			await expect.poll(() => getImageRows(page).count()).toBe(initialRowCount - 2);
			await expect(page.getByRole('button', { name: /^Remove Selected/ })).toHaveCount(0);
		});

		test('should continue bulk removal after a failed image and refresh successful results', async ({ page }) => {
			expect(realImages.length, 'At least two images are required for bulk remove test').toBeGreaterThanOrEqual(2);
			const initialListResponse = page.waitForResponse(
				(response) => response.request().method() === 'GET' && new URL(response.url()).pathname === ROUTES.apiImages
			);
			await navigateToImages(page);
			const initialPage = await readList<ImageSummary>(await initialListResponse, 'Load initial images page');
			const initialRowCount = initialPage.data.length;

			const rows = getImageRows(page);
			await expect(rows).toHaveCount(initialRowCount);
			const mock = await mockImageDeleteFlow(page, true);

			await rows.nth(0).getByRole('checkbox', { name: 'Select row', exact: true }).check();
			await rows.nth(1).getByRole('checkbox', { name: 'Select row', exact: true }).check();
			await page.getByRole('button', { name: 'Remove Selected (2)', exact: true }).click();

			const dialog = page.getByRole('dialog');
			await dialog.getByRole('button', { name: 'Remove', exact: true }).click();

			await expect.poll(() => mock.deleteRequestCount).toBe(2);
			expect(mock.maxInFlight).toBe(1);
			await expect(
				page
					.getByRole('region', { name: 'Notifications alt+T', exact: true })
					.getByRole('listitem')
					.filter({ hasText: 'Removed 1 of 2' })
			).toBeVisible();
			await expect.poll(() => getImageRows(page).count()).toBe(initialRowCount - 1);
			await expect(page.getByRole('button', { name: /^Remove Selected/ })).toHaveCount(0);
		});

		test('should call prune API on prune click and confirmation', async ({ page }) => {
			await navigateToImages(page);

			let pruneButton = page.getByRole('button', { name: 'Prune Unused' });
			await expect(
				pruneButton
					.or(page.getByRole('button', { name: 'More actions' }))
					.filter({ visible: true })
					.first()
			).toBeVisible();
			const isDirectlyVisible = await pruneButton.isVisible();

			if (!isDirectlyVisible) {
				await page.getByRole('button', { name: 'More actions' }).click();
				pruneButton = page.getByRole('menuitem', { name: 'Prune Unused' });
			}

			await pruneButton.click();

			const dialog = page.getByRole('dialog');
			await expect(dialog.getByRole('heading', { name: 'Prune Unused Images', exact: true })).toBeVisible();
			const pruneResponsePromise = page.waitForResponse(
				(response) =>
					response.request().method() === 'POST' && new URL(response.url()).pathname === '/api/agents/0/images/prune'
			);
			await dialog.getByRole('button', { name: 'Prune Images', exact: true }).click();
			await readApiData<Record<string, unknown>>(await pruneResponsePromise, 'Prune dangling images');

			await expect(
				page
					.getByRole('region', { name: 'Notifications alt+T', exact: true })
					.getByRole('listitem')
					.filter({ hasText: 'pruned' })
			).toBeVisible({
				timeout: 10000
			});
		});

		test('should pull image via form', { timeout: 180_000 }, async ({ page }) => {
			await navigateToImages(page);

			await page.getByRole('button', { name: 'Pull Image' }).click();
			const dialogHeading = page.getByRole('heading', { name: 'Pull Image' });
			await expect(dialogHeading).toBeVisible();
			await waitForDialogReady(page.getByRole('dialog'));

			await page.getByRole('textbox', { name: 'Image Name *' }).fill('public.ecr.aws/docker/library/alpine');
			await page.getByRole('textbox', { name: 'Tag' }).fill('3.20');
			await expect(page.getByRole('textbox', { name: 'Image Name *' })).toHaveValue(
				'public.ecr.aws/docker/library/alpine'
			);
			await expect(page.getByRole('textbox', { name: 'Tag' })).toHaveValue('3.20');

			await page.getByRole('button', { name: 'Pull', exact: true }).click();

			await expect(dialogHeading).toBeHidden({ timeout: 120_000 });
		});
	});
});

test.describe('Update checks', () => {
	const ROUTES = {
		page: '/images',
		apiImageUpdatesCheck: '/api/agents/0/images/updates/check',
		apiImageUpdatesSummary: '/api/agents/0/images/updates/summary'
	};

	const TEST_IMAGE_REFS = {
		nginx: 'public.ecr.aws/nginx/nginx:stable-alpine',
		alpine: 'public.ecr.aws/docker/library/alpine:3.20',
		busybox: 'public.ecr.aws/docker/library/busybox:1.37'
	};

	async function navigateToImages(page: Page) {
		await patchUserPreferences(page, { tablePreferences: { 'arcane-image-table': {} } });
		await page.goto(ROUTES.page);
		await page.waitForLoadState('load');
	}

	async function fetchImagesTotal(page: Page, updatesFilter?: string): Promise<number> {
		const params = new URLSearchParams({ start: '0', limit: '1' });
		if (updatesFilter) {
			params.set('updates', updatesFilter);
		}

		const result = await readList(
			await page.request.get(`/api/agents/0/images?${params.toString()}`),
			'List filtered images'
		);
		const total = result.pagination?.totalItems;
		if (total === undefined) throw new Error('Image list must include a total');
		return total;
	}

	async function getCheckUpdatesAction(page: Page): Promise<Locator> {
		await expect(page.getByRole('heading', { name: 'Images', exact: true })).toBeVisible();

		const directButton = page
			.getByRole('button', { name: 'Check Updates', exact: true })
			.filter({ visible: true })
			.first();

		const menuTrigger = page.getByRole('button', { name: 'More actions' }).filter({ visible: true }).first();
		await expect(directButton.or(menuTrigger).first()).toBeVisible();
		if (await directButton.isVisible()) return directButton;

		await menuTrigger.click();

		const menu = page.getByRole('menu').filter({ visible: true }).last();
		await expect(menu).toBeVisible();
		const menuItem = menu.getByRole('menuitem', { name: 'Check Updates', exact: true }).first();
		await expect(menuItem).toBeVisible();
		return menuItem;
	}

	async function openImageUpdateCard(page: Page, trigger: Locator): Promise<Locator> {
		const usesTouchPopover = await page.evaluate(() => window.matchMedia('(hover: none)').matches);
		if (usesTouchPopover) {
			await trigger.click();
		} else {
			await trigger.hover();
		}

		const content = page.locator('[data-open="true"]').filter({ visible: true }).last();
		await expect(content).toBeVisible();
		return content;
	}

	test.describe('Image Update UI - Check All Updates Button', () => {
		test('should trigger bulk update check when clicking Check Updates button', async ({ page }) => {
			await page.route(
				(url) => url.pathname === ROUTES.apiImageUpdatesCheck && url.searchParams.get('action') === 'all',
				async (route) => {
					await route.fulfill({
						status: 200,
						contentType: 'application/json',
						body: JSON.stringify({ success: true, data: {} })
					});
				}
			);
			await navigateToImages(page);

			const checkUpdatesButton = await getCheckUpdatesAction(page);
			await expect(checkUpdatesButton).toBeVisible();

			const checkAllResponsePromise = page.waitForResponse((response) => {
				const request = response.request();
				if (request.method() !== 'POST') return false;
				const url = new URL(response.url());
				return url.pathname === ROUTES.apiImageUpdatesCheck && url.searchParams.get('action') === 'all';
			});

			await checkUpdatesButton.click();

			const checkAllResponse = await checkAllResponsePromise;
			expect(checkAllResponse.ok()).toBeTruthy();

			await expect(
				page.getByRole('region', { name: 'Notifications alt+T', exact: true }).getByRole('listitem')
			).toBeVisible({ timeout: 60000 });
		});
	});

	test.describe('Image Update UI - Individual Image Update Check via Hover Card', () => {
		test('should show hover card tooltip when hovering over update status icon', async ({ page }) => {
			const realImages = await fetchImagesWithRetry(page);
			expect(realImages.length, 'No images available').toBeGreaterThan(0);

			await navigateToImages(page);

			await expect(page.getByRole('table')).toBeVisible();

			const firstRow = page
				.getByRole('row')
				.filter({ has: page.getByTestId('image-update-trigger') })
				.first();
			await expect(firstRow).toBeVisible();

			// Look for the update status icon trigger element (Tooltip.Trigger wraps a span)
			const updateStatusTrigger = firstRow.getByTestId('image-update-trigger').first();
			await openImageUpdateCard(page, updateStatusTrigger);
		});

		test('should allow triggering individual image update check from hover card', async ({ page }) => {
			const fixtures = await readList<{ id: string; repoTags: string[] }>(
				await page.request.get('/api/agents/0/images', {
					params: { search: TEST_IMAGE_REFS.busybox }
				}),
				'Find BusyBox fixture'
			);
			const testImage = fixtures.data.find((image) => image.repoTags?.includes(TEST_IMAGE_REFS.busybox));
			if (!testImage) throw new Error('BusyBox fixture must be present');
			await navigateToImages(page);
			const filteredImagesResponse = page.waitForResponse((response) => {
				const url = new URL(response.url());
				return (
					response.request().method() === 'GET' &&
					url.pathname === '/api/agents/0/images' &&
					url.searchParams.get('search') === testImage.id
				);
			});
			await page.getByPlaceholder('Search…').first().fill(testImage.id);
			const filteredResponse = await filteredImagesResponse;
			expect(filteredResponse.ok()).toBe(true);
			await filteredResponse.finished();
			await expect(page.getByRole('table').locator('tbody tr')).toHaveCount(1);
			const row = page.getByRole('row').filter({ has: page.locator(`a[href^="/images/${testImage.id}?"]`) });
			const trigger = row.getByTestId('image-update-trigger');
			await expect(trigger).toBeVisible();
			const responsePromise = page.waitForResponse(
				(response) =>
					response.request().method() === 'POST' &&
					decodeURIComponent(new URL(response.url()).pathname) === `/api/agents/0/images/updates/check/${testImage.id}`
			);
			if (await trigger.evaluate((element) => element.tagName === 'BUTTON')) {
				await trigger.click();
			} else {
				const updateCard = await openImageUpdateCard(page, trigger);
				await updateCard.getByRole('button', { name: 'Re-check Updates', exact: true }).click();
			}
			expect((await responsePromise).ok()).toBe(true);
			await expect(page.locator('li[data-sonner-toast]').first()).toBeVisible();
		});
	});

	test.describe('Image Update UI - Skip Version', () => {
		test(
			'should skip a version, keep it skipped after a check, and undo it',
			{ timeout: 120_000 },
			async ({ page, registerCleanup }) => {
				const repository = 'public.ecr.aws/docker/library/busybox';
				const reference = `${repository}:stable-musl`;
				const pull = await page.request.post('/api/agents/0/images/pull', {
					data: { imageName: `${repository}:1.36.1` }
				});
				expect(pull.ok(), 'Pull outdated image').toBe(true);
				await pull.body();
				const images = await readList<{ id: string; repoTags: string[] }>(
					await page.request.get('/api/agents/0/images', { params: { search: `${repository}:1.36.1` } }),
					'Find outdated image'
				);
				const image = images.data.find(({ repoTags }) => repoTags?.includes(`${repository}:1.36.1`));
				if (!image) throw new Error('Outdated image must be present');
				const tagged = await page.request.post(`/api/agents/0/images/${image.id}/tag`, {
					data: { repository, tag: 'stable-musl' }
				});
				expect(tagged.ok(), 'Tag outdated image').toBe(true);
				const checkUpdates = async () => {
					let result: ImageUpdateInfo | undefined;
					await expect(async () => {
						const checked = await page.request.post(ROUTES.apiImageUpdatesCheck, {
							params: { action: 'batch' },
							data: { imageRefs: [reference] }
						});
						result = (await readApiData<Record<string, ImageUpdateInfo>>(checked, 'Check outdated image'))[reference];
						expect(result.error ?? '', 'Registry check').toBe('');
					}).toPass({ timeout: 30_000 });
					return result;
				};
				const available = await checkUpdates();
				registerCleanup(async () => {
					await page.request.put('/api/agents/0/images/updates/skip', {
						data: { imageRef: reference, target: available?.latestDigest, skipped: false }
					});
					await page.request.delete(`/api/agents/0/images/${image.id}/tag`, { params: { reference } });
				});
				expect(available).toMatchObject({ hasUpdate: true });

				await navigateToImages(page);
				await page.getByPlaceholder('Search…').first().fill(image.id);
				await expect(page.getByRole('table').locator('tbody tr')).toHaveCount(1);
				const trigger = page
					.getByRole('row')
					.filter({ has: page.locator(`a[href^="/images/${image.id}?"]`) })
					.getByTestId('image-update-trigger');
				await expect(trigger).toHaveText(/Update$/);

				const skipCard = await openImageUpdateCard(page, trigger);
				await skipCard.getByRole('button', { name: 'Skip this version', exact: true }).click();
				await expect(trigger).toHaveText('Skipped');
				expect(await checkUpdates()).toMatchObject({ hasUpdate: false, skipped: true });
				await page.reload();
				await page.getByPlaceholder('Search…').first().fill(image.id);
				await expect(page.getByRole('table').locator('tbody tr')).toHaveCount(1);
				await expect(trigger).toHaveText('Skipped');

				const undoCard = await openImageUpdateCard(page, trigger);
				await undoCard.getByRole('button', { name: 'Stop skipping this version', exact: true }).click();
				await expect(trigger).toHaveText(/Update$/);
				expect(await checkUpdates()).toMatchObject({ hasUpdate: true });
			}
		);
	});

	test.describe('Image Update API Endpoints', () => {
		test('should get update summary via API', async ({ page }) => {
			const res = await page.request.get(ROUTES.apiImageUpdatesSummary);

			expect(res.status()).toBe(200);

			const json = await readApiData<ImageUpdateSummary>(res, 'Get image update summary');

			const [imagesTotal, hasUpdateTotal] = await Promise.all([
				fetchImagesTotal(page),
				fetchImagesTotal(page, 'has_update')
			]);

			expect(json.totalImages).toBe(imagesTotal);
			expect(json.imagesWithUpdates).toBe(hasUpdateTotal);
		});
	});

	test.describe('Batch Update Checks', () => {
		test('should reject empty batch request', async ({ page }) => {
			const res = await page.request.post(ROUTES.apiImageUpdatesCheck, {
				params: { action: 'batch' },
				data: {
					imageRefs: []
				}
			});

			expect(res.status()).toBe(400);
		});

		test('should handle mixed valid and invalid images in batch', async ({ page }) => {
			const invalidRef = '127.0.0.1:1/nonexistent:latest';
			const imageRefs = [TEST_IMAGE_REFS.nginx, invalidRef];

			const res = await page.request.post(ROUTES.apiImageUpdatesCheck, {
				params: { action: 'batch' },
				data: {
					imageRefs
				}
			});

			expect(res.status()).toBe(200);

			const json = await readApiData<Record<string, ImageUpdateInfo>>(res, 'Check image updates');

			expect(json[TEST_IMAGE_REFS.nginx]).toBeDefined();

			const invalidResult = json[invalidRef];
			expect(invalidResult.error).toBeTruthy();
		});
	});
});
