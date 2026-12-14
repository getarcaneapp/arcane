import { test, expect, type Page } from '../fixtures/test.fixture';
import { sortByColumn } from '../utils/table-actions.util';

const remoteEnvironment = {
	id: 'remote-preview-test',
	name: 'Remote Preview',
	apiUrl: 'agent://remote-preview-test',
	status: 'online',
	enabled: true
};

const remoteContainer = {
	id: 'remote-preview-container',
	names: ['remote-preview-web'],
	image: 'nginx:latest',
	imageId: 'sha256:remote-preview',
	command: 'nginx',
	created: Math.floor(Date.now() / 1000),
	state: 'exited',
	status: 'Exited (0)',
	labels: {},
	ports: [],
	mounts: [],
	networkSettings: { networks: {} }
};

function paginated<T>(data: T[], counts?: Record<string, number>) {
	return {
		success: true,
		data,
		counts,
		pagination: {
			totalPages: 1,
			totalItems: data.length,
			currentPage: 1,
			itemsPerPage: 20,
			grandTotalItems: data.length
		}
	};
}

type Preferences = Record<string, unknown>;

// Serves the signed-in user with these preferences without saving them, so other specs keep the defaults.
async function withPreferences(
	page: Page,
	preferences: () => Preferences,
	environments?: object[],
	onSave?: (patch: Preferences) => void
) {
	let localPrefs: Preferences = { tablePreferences: {} };
	let currentUser = (await (await page.request.get('/api/auth/me')).json()).data as {
		preferences?: Preferences;
	};
	const mergePrefs = (base: Preferences | undefined, patch: Preferences): Preferences => {
		const merged: Preferences = { ...base, ...patch };
		if (patch.tablePreferences && typeof patch.tablePreferences === 'object') {
			merged.tablePreferences = {
				...(base?.tablePreferences as Record<string, unknown> | undefined),
				...(patch.tablePreferences as Record<string, unknown>)
			};
		}
		return merged;
	};
	const applyPrefs = (user: { preferences?: Preferences }) => ({
		...user,
		preferences: mergePrefs(
			mergePrefs({ ...user.preferences, tablePreferences: {} }, localPrefs),
			preferences()
		)
	});

	await page.route(/\/api\/auth\/(?:me|bootstrap)(?:\?.*)?$/, async (route) => {
		const response = await route.fetch();
		const body = await response.json();
		const bootstrap = new URL(route.request().url()).pathname.endsWith('/bootstrap');
		const user = bootstrap ? body.data.user : body.data;
		currentUser = user;
		const patchedUser = applyPrefs(user);
		await route.fulfill({
			response,
			json: {
				...body,
				data: bootstrap
					? {
							...body.data,
							user: patchedUser,
							environments: environments ? paginated(environments) : body.data.environments
						}
					: patchedUser
			}
		});
	});
	await page.route(/\/api\/auth\/me\/profile(?:\?.*)?$/, async (route) => {
		const patch = (route.request().postDataJSON()?.preferences ?? {}) as Preferences;
		localPrefs = mergePrefs(localPrefs, patch);
		onSave?.(patch);
		await route.fulfill({
			json: {
				success: true,
				data: applyPrefs(currentUser)
			}
		});
	});
}

// Lists the real local environment plus a mocked remote one, and keeps the live stream from replacing that list.
// The merged request gets the real local rows plus the remote row, or a remote failure while `remote.failure` is set.
async function mockRemoteEnvironment(page: Page, preferences: Preferences = {}) {
	const remote: { failure?: string } = {};
	const local = await page.request.get('/api/agents/0');
	const localEnvironment = (await local.json()).data;
	await withPreferences(page, () => preferences, [localEnvironment, remoteEnvironment]);
	await page.route(/\/api\/stream(?:\?.*)?$/, (route) => route.abort());
	await page.route(/\/api\/agents(?:\?.*)?$/, (route) =>
		route.fulfill({ json: paginated([localEnvironment, remoteEnvironment]) })
	);
	await page.route(
		new RegExp(`/api/agents/0(?:,|%2C)${remoteEnvironment.id}/containers(?:\\?.*)?$`),
		async (route) => {
			const url = new URL(route.request().url());
			const query = new URLSearchParams(url.search);
			const descending = query.get('sort') === 'environment' && query.get('order') === 'desc';
			query.delete('sort');
			query.delete('order');
			const localPage = await (await page.request.get(`/api/agents/0/containers?${query}`)).json();
			const localRows = localPage.data.map((row: object) => ({
				...row,
				environmentId: localEnvironment.id,
				environmentName: localEnvironment.name
			}));
			const remoteRows = remote.failure
				? []
				: [
						{
							...remoteContainer,
							environmentId: remoteEnvironment.id,
							environmentName: remoteEnvironment.name
						}
					];
			const rows = descending ? [...remoteRows, ...localRows] : [...localRows, ...remoteRows];
			await route.fulfill({
				json: {
					...paginated(rows, localPage.counts),
					failedEnvironments: remote.failure
						? [
								{
									environment: { id: remoteEnvironment.id, name: remoteEnvironment.id },
									message: remote.failure
								}
							]
						: undefined
				}
			});
		}
	);
	await page.route(
		new RegExp(`/api/agents/${remoteEnvironment.id}/containers(?:\\?.*)?$`),
		(route) =>
			route.fulfill({
				json: paginated([remoteContainer], {
					runningContainers: 0,
					stoppedContainers: 1,
					totalContainers: 1
				})
			})
	);
	return remote;
}

test.describe('All environments', () => {
	test('the environment label style is saved to the user preferences', async ({ page }) => {
		let saved: Preferences = {};
		await withPreferences(
			page,
			() => saved,
			undefined,
			(patch) => {
				saved = { ...saved, ...patch };
			}
		);

		await page.goto('/account?tab=preferences');
		const agents = page
			.getByRole('navigation', { name: 'Settings', exact: true })
			.getByRole('button', { name: 'Agents', exact: true });
		await agents.click();
		const labelStyle = page.locator('#account-environment-label-style');
		await expect(labelStyle).toContainText('Name');

		await labelStyle.click();
		await page.getByRole('option', { name: 'Color dot', exact: true }).click();
		await expect.poll(() => saved.environmentLabelStyle).toBe('dot');

		await page.reload();
		await agents.click();
		await expect(labelStyle).toContainText('Color dot');
	});

	test('lists rows from every environment and links details to their environment', async ({
		page
	}) => {
		await mockRemoteEnvironment(page);

		await page.goto('/containers');

		await expect(page.getByRole('button', { name: 'Sort by Agent', exact: true })).toBeVisible();
		const remoteRow = page.getByRole('row').filter({ hasText: 'remote-preview-web' });
		await expect(remoteRow).toContainText(remoteEnvironment.name);
		await expect(remoteRow.getByRole('link', { name: 'remote-preview-web' })).toHaveAttribute(
			'href',
			`/containers/${remoteContainer.id}?env=${remoteEnvironment.id}`
		);
	});

	test('the environment filter queries only the picked environments', async ({ page }) => {
		await mockRemoteEnvironment(page);

		await page.goto('/containers');
		await expect(page.getByRole('row').filter({ hasText: 'remote-preview-web' })).toBeVisible();

		const listRequests: string[] = [];
		page.on('request', (request) => {
			if (/\/api\/agents\/[^/]+\/containers(?:\?.*)?$/.test(request.url()))
				listRequests.push(request.url());
		});
		await page.getByTestId('facet-agent-trigger').click();
		await page.getByTestId(`facet-agent-option-${remoteEnvironment.id}`).click();

		await expect.poll(() => listRequests.length).toBeGreaterThan(0);
		expect(listRequests.every((url) => url.includes(`/api/agents/${remoteEnvironment.id}/`))).toBe(
			true
		);
		expect(listRequests.some((url) => /[?&]environment=/.test(url))).toBe(false);
		await expect(page.getByRole('row').filter({ hasText: 'remote-preview-web' })).toBeVisible();
	});

	test('a failed environment is named inline and can be retried', async ({ page }) => {
		const remote = await mockRemoteEnvironment(page);
		remote.failure = 'remote unavailable';

		await page.goto('/containers');
		const indicator = page.getByRole('button', { name: '1 unavailable', exact: true });
		await indicator.click();
		const issues = page
			.locator('[data-slot="popover-content"]')
			.filter({ hasText: remoteEnvironment.name });
		await expect(issues).toContainText('remote unavailable');
		await expect(page.getByRole('row').filter({ hasText: 'remote-preview-web' })).toHaveCount(0);

		remote.failure = undefined;
		await issues.getByRole('button', { name: 'Retry', exact: true }).click();

		await expect(page.getByRole('row').filter({ hasText: 'remote-preview-web' })).toBeVisible();
		await expect(indicator).toHaveCount(0);
	});

	test('can switch build destinations after an agent fails to load settings', async ({ page }) => {
		await mockRemoteEnvironment(page);
		await page.route(`**/api/agents/${remoteEnvironment.id}/settings`, (route) =>
			route.fulfill({ status: 503, json: { message: 'Agent unavailable' } })
		);
		await page.goto('/images/builds');
		const picker = page.locator('#destination-environment');
		const tags = page.locator('#image-tags');
		await expect(tags).toBeEnabled();
		const localName = await picker.innerText();
		await picker.click();
		await page.getByRole('option', { name: remoteEnvironment.name }).click();
		await expect(tags).toBeDisabled();
		await expect(page.getByRole('alert').filter({ hasText: 'Agent unavailable' })).toBeVisible({
			timeout: 15000
		});
		await picker.click();
		await page.getByRole('option', { name: localName.trim() }).click();
		await expect(tags).toBeEnabled();
	});

	test('the build history popup warns when an agent fails and no builds are returned', async ({
		page
	}) => {
		await mockRemoteEnvironment(page);
		await page.route(
			new RegExp(`/api/agents/0(?:,|%2C)${remoteEnvironment.id}/images/builds(?:\\?.*)?$`),
			(route) =>
				route.fulfill({
					json: {
						...paginated([]),
						failedEnvironments: [{ environment: remoteEnvironment, message: 'remote unavailable' }]
					}
				})
		);

		await page.goto('/images/builds');
		await page.getByRole('button', { name: 'Build History', exact: true }).click();
		const menu = page.getByRole('menu');
		await expect(menu.getByRole('alert')).toContainText(
			`${remoteEnvironment.name} (remote unavailable)`
		);
		await expect(menu.getByText('No builds yet', { exact: true })).toHaveCount(0);
	});

	test('page-wide confirmations count environments without listing them', async ({ page }) => {
		await mockRemoteEnvironment(page);

		await page.goto('/projects');
		await page.getByRole('button', { name: 'Update Projects', exact: true }).click();

		const dialog = page.getByRole('dialog');
		await expect(dialog).toContainText('This runs on all 2 agents.');
		await expect(dialog).not.toContainText(remoteEnvironment.name);
		await dialog.getByRole('button', { name: 'Cancel', exact: true }).click();
	});

	test('sorting by environment asks the server for the merged order', async ({ page }) => {
		await mockRemoteEnvironment(page);
		const listRequests: string[] = [];
		page.on('request', (request) => {
			if (/\/api\/agents\/[^/]+\/containers(?:\?.*)?$/.test(request.url()))
				listRequests.push(request.url());
		});

		await page.goto('/containers');
		await expect(page.getByRole('row').filter({ hasText: 'remote-preview-web' })).toBeVisible();
		await sortByColumn(page, 'Agent', 'desc');

		await expect(page.getByRole('row').nth(1)).toContainText(remoteEnvironment.name);
		expect(
			listRequests.some((url) => /[?&]sort=environment/.test(url) && /[?&]order=desc/.test(url))
		).toBe(true);
	});

	test('the dot label style shows the environment name on hover', async ({ page }) => {
		await mockRemoteEnvironment(page, { environmentLabelStyle: 'dot' });

		await page.goto('/containers');
		const remoteRow = page.getByRole('row').filter({ hasText: 'remote-preview-web' });
		await expect(remoteRow).toBeVisible();
		await expect(remoteRow).not.toContainText(remoteEnvironment.name);

		// The row shows only the dot, so the visible name is the tooltip.
		await expect(async () => {
			await page.mouse.move(0, 0);
			await remoteRow.getByLabel(remoteEnvironment.name).hover();
			await expect(page.getByText(remoteEnvironment.name, { exact: true })).toBeVisible({
				timeout: 1_000
			});
		}).toPass();
	});
});
