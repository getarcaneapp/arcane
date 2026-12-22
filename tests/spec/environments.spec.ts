import { patchUserPreferences, waitForDialogReady } from '../utils/playwright.util';
import { removeCreatedEnvironments, readApiData } from '../utils/fetch.util';
import {
	test,
	expect,
	type Locator,
	type Page,
	type Request,
	type Route
} from '../fixtures/test.fixture';
import { expect as vitestExpect } from 'vite-plus/test';

type DeploymentSnippet = {
	enrollmentToken: string;
	dockerRun: string;
	dockerCompose: string;
};

test.describe('Settings', () => {
	const LOCAL_ENV_ID = '0';
	const NAME_PLACEHOLDER = 'My Lab Server';

	async function openEnvironment(page: Page, environmentId: string) {
		await page.goto(`/agents/${environmentId}`);
		await page.waitForLoadState('load');
		await expect(environmentTitleButton(page)).toBeVisible();
		await expect(page.getByRole('button', { name: 'Save', exact: true }).first()).toBeVisible();
	}

	function environmentTitleButton(page: Page) {
		return page.locator('h1 button').first();
	}

	async function renameEnvironmentInHeader(page: Page, newName: string) {
		await environmentTitleButton(page).click();
		const nameInput = page.getByPlaceholder(NAME_PLACEHOLDER);
		await expect(nameInput).toBeVisible();
		await nameInput.fill(newName);
		await nameInput.press('Enter');
		await expect(environmentTitleButton(page)).toHaveText(newName);
	}

	async function createAgentEnvironmentViaUI(
		page: Page,
		environmentName: string,
		environmentIds: Set<string>
	) {
		await page.goto('/agents');
		await page.waitForLoadState('load');

		await page.getByRole('button', { name: 'Add Agent', exact: true }).click();
		await expect(page.getByText('Create New Agent')).toBeVisible();

		const dialog = page.getByRole('dialog');
		await waitForDialogReady(dialog);
		await dialog.getByPlaceholder('Remote Docker Host').fill(environmentName);
		const createResponsePromise = page.waitForResponse(
			(response) =>
				response.request().method() === 'POST' && new URL(response.url()).pathname === '/api/agents'
		);
		const deploymentResponsePromise = page.waitForResponse(
			(response) =>
				response.request().method() === 'POST' &&
				new URL(response.url()).pathname.startsWith('/api/agents/') &&
				new URL(response.url()).pathname.endsWith('/deployment')
		);
		await page.getByRole('button', { name: 'Generate Agent Configuration', exact: true }).click();
		const createResponse = await createResponsePromise;
		expect(createResponse.ok(), 'Create agent environment').toBeTruthy();
		expect(createResponse.request().postDataJSON()).toEqual({ name: environmentName });
		const created: { data: { id: string; apiKey?: string } } = await createResponse.json();
		environmentIds.add(created.data.id);
		expect(created.data.id).toBeTruthy();
		expect(created.data.apiKey).toBeUndefined();

		const deploymentResponse = await deploymentResponsePromise;
		expect(new URL(deploymentResponse.url()).pathname).toBe(
			`/api/agents/${created.data.id}/deployment`
		);
		expect(deploymentResponse.ok(), 'Generate deployment snippets').toBeTruthy();
		const deployment = await readApiData<DeploymentSnippet>(
			deploymentResponse,
			'Generate deployment snippets'
		);
		expect(deployment.enrollmentToken.startsWith('arc_etkn_')).toBe(true);
		expect(deployment.dockerRun).toContain(`ARCANE_AGENT_TOKEN=${deployment.enrollmentToken}`);
		expect(deployment.dockerCompose).toContain(`ARCANE_AGENT_TOKEN=${deployment.enrollmentToken}`);

		await expect(
			page.getByRole('heading', { name: 'Agent Created Successfully', exact: true })
		).toBeVisible();
		await expect(dialog.getByText(deployment.enrollmentToken, { exact: true })).toBeVisible();
		await expect(
			dialog.locator('pre code').filter({ hasText: 'ARCANE_AGENT_TOKEN=' }).first()
		).toBeVisible();
		await page.getByRole('button', { name: 'Done', exact: true }).click();
		await expect(page.getByRole('button', { name: environmentName, exact: true })).toBeVisible();
		return { id: created.data.id, enrollmentToken: deployment.enrollmentToken };
	}

	async function openLocalSettings(page: Page, category: string) {
		await page.goto(`/settings/${category}?env=${LOCAL_ENV_ID}`);
		await page.waitForLoadState('load');
		await expect(page.getByText('Applying settings for', { exact: true })).toBeVisible();
	}

	async function saveAndWaitForPatch(page: Page, expectedPath: string) {
		const saveButton = page.getByRole('button', { name: 'Save', exact: true }).first();
		await expect(saveButton).toBeEnabled();

		const responsePromise = page.waitForResponse((response) => {
			const request = response.request();
			if (request.method() !== 'PATCH') return false;
			const url = new URL(response.url());
			return url.pathname === expectedPath;
		});

		await saveButton.click();
		const response = await responsePromise;
		expect(response.ok(), `Expected successful PATCH to ${expectedPath}`).toBeTruthy();
		await expect(saveButton).toBeDisabled({ timeout: 10000 });
		return response.request();
	}

	async function selectSettingOption(page: Page, trigger: Locator, optionText: string) {
		await expect(trigger).toBeVisible();
		await trigger.click();
		const option = page.getByRole('option').filter({ hasText: optionText }).first();
		await expect(option).toBeVisible();
		await option.click();
	}

	test.describe('Environment Settings UI', () => {
		const settingKeys = new Set([
			'baseServerUrl',
			'followProjectSymlinks',
			'defaultDeployPullPolicy',
			'trivyNetwork',
			'trivyResourceLimitsEnabled',
			'trivyMemoryLimitMb',
			'trivyCpuLimit'
		]);
		let originalSettings: Record<string, string> = {};
		test.beforeEach(async ({ page }) => {
			originalSettings = {};
			const response = await page.request.get(`/api/agents/${LOCAL_ENV_ID}/settings`);
			expect(response.ok(), 'Read original environment settings').toBe(true);
			const { settings }: { settings: Array<{ key: string; value: string }> } =
				await response.json();
			expect(Array.isArray(settings)).toBe(true);
			originalSettings = Object.fromEntries(
				settings
					.filter((setting) => settingKeys.has(setting.key))
					.map((setting) => [setting.key, setting.value])
			);
		});
		test.afterEach(async ({ page }) => {
			if (Object.keys(originalSettings).length === 0) return;
			try {
				const currentResponse = await page.request.get(`/api/agents/${LOCAL_ENV_ID}/settings`);
				expect(currentResponse.ok()).toBe(true);
				const { settings: current }: { settings: Array<{ key: string; value: string }> } =
					await currentResponse.json();
				const changed = Object.fromEntries(
					Object.entries(originalSettings).filter(
						([key, value]) => current.find((setting) => setting.key === key)?.value !== value
					)
				);
				if (Object.keys(changed).length === 0) return;
				const response = await page.request.patch(`/api/agents/${LOCAL_ENV_ID}/settings`, {
					data: changed
				});
				expect(
					response.ok(),
					`Restore environment settings: ${response.status()} ${await response.text()}`
				).toBe(true);
				const restoredResponse = await page.request.get(`/api/agents/${LOCAL_ENV_ID}/settings`);
				expect(restoredResponse.ok()).toBe(true);
				const { settings: restored }: { settings: Array<{ key: string; value: string }> } =
					await restoredResponse.json();
				expect(
					Object.fromEntries(
						restored
							.filter((setting) => settingKeys.has(setting.key))
							.map((setting) => [setting.key, setting.value])
					)
				).toEqual(originalSettings);
			} catch (error) {
				vitestExpect.soft(false, `Restore environment settings: ${String(error)}`).toBe(true);
			}
		});

		test('should keep primary tabs selectable and restore them from the URL', async ({ page }) => {
			await page.goto(`/agents/${LOCAL_ENV_ID}?tab=engine`);
			await page.waitForLoadState('load');

			await expect.poll(() => new URL(page.url()).searchParams.get('tab')).toBe('engine');
			await expect(page.getByRole('tab', { name: 'Engine', exact: true })).toHaveAttribute(
				'data-state',
				'active'
			);

			const featuresTab = page.getByRole('tab', { name: 'Features', exact: true });
			await featuresTab.click();
			await expect.poll(() => new URL(page.url()).searchParams.get('tab')).toBe('features');
			await page.reload();
			await expect(featuresTab).toHaveAttribute('data-state', 'active');

			await page.goto(`/agents/${LOCAL_ENV_ID}?source=e2e&tab=invalid#tab-state`);
			await expect.poll(() => new URL(page.url()).searchParams.get('tab')).toBe('features');
			const canonicalUrl = new URL(page.url());
			expect(canonicalUrl.searchParams.get('source')).toBe('e2e');
			expect(canonicalUrl.hash).toBe('#tab-state');
			await expect(page.getByRole('tab', { name: 'Features', exact: true })).toHaveAttribute(
				'data-state',
				'active'
			);
			await expect(page.getByRole('heading', { name: 'Features', exact: true })).toBeVisible();
			await expect(
				page.getByRole('switch', { name: 'Vulnerability management', exact: true })
			).toBeVisible();
			await expect(
				page.getByRole('switch', { name: 'Metrics History', exact: true })
			).toBeEnabled();
		});

		test('should show job run history on the History tab', async ({ page }) => {
			await page.goto(`/agents/${LOCAL_ENV_ID}?tab=history&job=event-cleanup`);
			await expect(page.getByRole('tab', { name: 'History', exact: true })).toHaveAttribute(
				'data-state',
				'active'
			);
			await expect(page.getByRole('heading', { name: 'Run history', exact: true })).toBeVisible();
			await expect(page.locator('#job-history-job')).toContainText('Event Cleanup');
		});

		test(
			'should update and save environment details',
			{ timeout: 120_000 },
			async ({ page, registerCleanup }) => {
				const envName = `settings-ui-${Date.now().toString().slice(-5)}`;
				const updatedName = `${envName}-updated`;
				const activityStatuses = new Map<string, number>();
				page.on('response', (response) => {
					const match = new URL(response.url()).pathname.match(
						/^\/api\/agents\/([^/]+)\/activities$/
					);
					if (match) activityStatuses.set(match[1], response.status());
				});
				const environmentIds = new Set<string>();

				registerCleanup(() => removeCreatedEnvironments(page, environmentIds, envName));
				const { id: environmentId, enrollmentToken } = await createAgentEnvironmentViaUI(
					page,
					envName,
					environmentIds
				);
				const environmentPath = `/api/agents/${environmentId}`;
				await expect.poll(() => activityStatuses.get(environmentId)).toBe(200);
				expect((await page.request.get('/api/auth/me', { timeout: 5_000 })).status()).toBe(200);
				await expect(page).toHaveURL('/agents?tab=environments');
				await page.getByRole('button', { name: envName, exact: true }).click();
				await expect(page).toHaveURL(/\/agents\/[^/?]+\?tab=[a-z]+$/);
				await expect(page.getByText(/^agent:\/\/settings-ui-/).first()).toBeVisible();

				await renameEnvironmentInHeader(page, updatedName);
				const nameRequest = await saveAndWaitForPatch(page, environmentPath);
				expect(nameRequest.postDataJSON()).toEqual({ name: updatedName });

				await page.reload();
				await expect(environmentTitleButton(page)).toHaveText(updatedName);

				await page.getByRole('tab', { name: 'Connection & Agent', exact: true }).click();
				const deploymentPath = `${environmentPath}/deployment`;
				await page.getByRole('button', { name: 'Generate Enrollment Token', exact: true }).click();
				const tokenDialog = page.getByRole('dialog');
				await expect(
					tokenDialog.getByRole('heading', { name: 'Generate Enrollment Token', exact: true })
				).toBeVisible();
				const tokenResponsePromise = page.waitForResponse(
					(response) =>
						response.request().method() === 'POST' &&
						new URL(response.url()).pathname === deploymentPath
				);
				await tokenDialog
					.getByRole('button', { name: 'Generate Enrollment Token', exact: true })
					.click();
				const tokenResponse = await tokenResponsePromise;
				expect(tokenResponse.ok(), 'Generate enrollment token').toBeTruthy();
				const generated = await readApiData<DeploymentSnippet>(
					tokenResponse,
					'Generate enrollment token'
				);
				expect(generated.enrollmentToken.startsWith('arc_etkn_')).toBe(true);
				expect(generated.enrollmentToken === enrollmentToken).toBe(false);

				await expect(page.getByText(generated.enrollmentToken, { exact: true })).toBeVisible();
				const generatedSnippet = page
					.locator('pre code')
					.filter({ hasText: `ARCANE_AGENT_TOKEN=${generated.enrollmentToken}` });
				await expect(generatedSnippet.first()).toBeVisible();
				await page.getByRole('button', { name: 'Dismiss', exact: true }).click();
				await expect(page.getByText(generated.enrollmentToken, { exact: true })).toBeHidden();

				await renameEnvironmentInHeader(page, `${updatedName}-again`);
				const secondNameRequest = await saveAndWaitForPatch(page, environmentPath);
				expect(secondNameRequest.postDataJSON()).toEqual({ name: `${updatedName}-again` });
			}
		);

		test('should update and save the base server URL in Docker settings', async ({ page }) => {
			await openLocalSettings(page, 'docker');

			const baseServerUrlInput = page.locator('#base-server-url');
			await expect(baseServerUrlInput).toBeVisible();

			const originalBaseServerUrl = await baseServerUrlInput.inputValue();
			const updatedBaseServerUrl = originalBaseServerUrl.endsWith('/e2e')
				? `${originalBaseServerUrl}-2`
				: `${originalBaseServerUrl}/e2e`;

			try {
				await baseServerUrlInput.fill(updatedBaseServerUrl);
				await expect(baseServerUrlInput).toHaveValue(updatedBaseServerUrl);
				await saveAndWaitForPatch(page, `/api/agents/${LOCAL_ENV_ID}/settings`);

				await page.reload();
				await expect(page.locator('#base-server-url')).toHaveValue(updatedBaseServerUrl, {
					timeout: 15000
				});
			} finally {
				if (!page.isClosed()) {
					const currentValue = await page.locator('#base-server-url').inputValue();
					if (currentValue !== originalBaseServerUrl) {
						await page.locator('#base-server-url').fill(originalBaseServerUrl);
						await saveAndWaitForPatch(page, `/api/agents/${LOCAL_ENV_ID}/settings`);
					}
				}
			}
		});

		test('should update and save the follow project symlinks setting from Storage & Limits', async ({
			page
		}) => {
			await openLocalSettings(page, 'storage');

			const followProjectSymlinksSwitch = page.locator('#follow-project-symlinks');
			await expect(followProjectSymlinksSwitch).toBeVisible();

			const originalChecked =
				(await followProjectSymlinksSwitch.getAttribute('aria-checked')) === 'true';
			const updatedChecked = !originalChecked;

			try {
				await followProjectSymlinksSwitch.click();
				await expect(followProjectSymlinksSwitch).toHaveAttribute(
					'aria-checked',
					String(updatedChecked)
				);

				const saveButton = page.getByRole('button', { name: 'Save', exact: true }).first();
				await expect(saveButton).toBeEnabled();

				const responsePromise = page.waitForResponse((response) => {
					const request = response.request();
					if (request.method() !== 'PATCH') return false;
					const url = new URL(response.url());
					return url.pathname === `/api/agents/${LOCAL_ENV_ID}/settings`;
				});

				await saveButton.click();
				const response = await responsePromise;
				expect(response.ok()).toBeTruthy();

				await page.reload();
				await expect(page.locator('#follow-project-symlinks')).toHaveAttribute(
					'aria-checked',
					String(updatedChecked)
				);
			} finally {
				if (!page.isClosed()) {
					const currentChecked =
						(await page.locator('#follow-project-symlinks').getAttribute('aria-checked')) ===
						'true';
					if (currentChecked !== originalChecked) {
						await page.locator('#follow-project-symlinks').click();
						await saveAndWaitForPatch(page, `/api/agents/${LOCAL_ENV_ID}/settings`);
					}
				}
			}
		});

		test('should reset unsaved environment detail changes', async ({ page, registerCleanup }) => {
			const envName = `settings-reset-${Date.now().toString().slice(-5)}`;
			const environmentIds = new Set<string>();
			registerCleanup(() => removeCreatedEnvironments(page, environmentIds, envName));
			const { id: environmentId } = await createAgentEnvironmentViaUI(
				page,
				envName,
				environmentIds
			);
			await openEnvironment(page, environmentId);
			const titleButton = environmentTitleButton(page);
			await renameEnvironmentInHeader(page, `${envName}-pending`);

			const saveButton = page.getByRole('button', { name: 'Save', exact: true }).first();
			const resetButton = page.getByRole('button', { name: 'Reset', exact: true }).first();
			await expect(saveButton).toBeEnabled();
			await expect(resetButton).toBeVisible();
			await resetButton.click();
			await expect(titleButton).toHaveText(envName);
			await expect(saveButton).toBeDisabled();

			await renameEnvironmentInHeader(page, `${envName}-discarded`);
			await expect(saveButton).toBeEnabled();
			await page.getByRole('link', { name: 'Back', exact: true }).first().click();
			const leaveDialog = page.getByRole('dialog');
			await expect(leaveDialog).toBeVisible();
			await leaveDialog.getByRole('button', { name: 'Cancel', exact: true }).click();
			await expect(leaveDialog).toBeHidden();
			await expect(page).toHaveURL(new RegExp(`/agents/${environmentId}(?:\\?|$)`));
			await expect(titleButton).toHaveText(`${envName}-discarded`);

			await page.getByRole('link', { name: 'Back', exact: true }).first().click();
			await expect(leaveDialog).toBeVisible();
			await leaveDialog.getByRole('button', { name: 'Leave without saving', exact: true }).click();
			await expect(page).toHaveURL('/agents?tab=environments');
			await expect(page.getByRole('heading', { name: 'Agents', exact: true })).toBeVisible();
			await page.getByRole('button', { name: envName, exact: true }).click();
			await expect(page).toHaveURL(new RegExp(`/agents/${environmentId}(?:\\?|$)`));
			await expect(environmentTitleButton(page)).toHaveText(envName);
		});

		test('should update and save the default deploy pull policy in Docker settings', async ({
			page
		}) => {
			await openLocalSettings(page, 'docker');

			const pullPolicyTrigger = page.locator('#defaultDeployPullPolicy');
			await expect(pullPolicyTrigger).toBeVisible();

			const originalValue = (await pullPolicyTrigger.textContent())?.trim() || 'Missing';
			const updatedValue = originalValue.includes('Always') ? 'Never' : 'Always';

			try {
				await selectSettingOption(page, pullPolicyTrigger, updatedValue);
				await expect(pullPolicyTrigger).toContainText(updatedValue);
				await saveAndWaitForPatch(page, `/api/agents/${LOCAL_ENV_ID}/settings`);

				await page.reload();
				await expect(page.locator('#defaultDeployPullPolicy')).toContainText(updatedValue, {
					timeout: 15000
				});
			} finally {
				if (!page.isClosed()) {
					const currentValue = (
						(await page.locator('#defaultDeployPullPolicy').textContent()) || ''
					).trim();
					if (!currentValue.includes(originalValue)) {
						await selectSettingOption(
							page,
							page.locator('#defaultDeployPullPolicy'),
							originalValue
						);
						await saveAndWaitForPatch(page, `/api/agents/${LOCAL_ENV_ID}/settings`);
					}
				}
			}
		});

		test(
			'should save decimal trivy CPU limits and reject negative values',
			{ timeout: 120_000 },
			async ({ page }) => {
				const settingsPath = `/api/agents/${LOCAL_ENV_ID}/settings`;
				const settingsResponse = await page.request.get(settingsPath);
				expect(settingsResponse.ok()).toBeTruthy();
				const { settings } = (await settingsResponse.json()) as {
					settings: Array<{ key: string; value: string }>;
				};
				const originalSettings = Object.fromEntries(
					settings
						.filter(({ key }) =>
							['trivyResourceLimitsEnabled', 'trivyCpuLimit', 'trivyMemoryLimitMb'].includes(key)
						)
						.map(({ key, value }) => [key, value])
				);
				expect(Object.keys(originalSettings)).toHaveLength(3);

				try {
					await openLocalSettings(page, 'security');
					const limits = page.getByRole('button', { name: /^Resource limits\b/ });
					await limits.click();
					await page.locator('#trivyResourceLimitsEnabledSwitch').setChecked(true);
					const cpuInput = page.getByRole('spinbutton', { name: 'CPU Limit (cores)', exact: true });
					await expect(cpuInput).toHaveAttribute('min', '0');
					await expect(cpuInput).toHaveAttribute('step', 'any');

					const values = ['0.5', '1.5', '2.5', '0.25', '1', '0'];
					if ((await cpuInput.inputValue()) === values[0]) values.reverse();

					for (const value of values) {
						await cpuInput.fill(value);
						expect(await cpuInput.evaluate((input: HTMLInputElement) => input.validity.valid)).toBe(
							true
						);
						const requestPromise = page.waitForRequest(
							(request) =>
								request.method() === 'PATCH' && new URL(request.url()).pathname === settingsPath
						);
						await saveAndWaitForPatch(page, settingsPath);
						const payload = (await requestPromise).postDataJSON() as Record<string, unknown>;
						expect(payload.trivyCpuLimit).toBe(value);
						expect(payload.trivyResourceLimitsEnabled ?? 'true').toBe('true');
						await page.reload();
						await limits.click();
						await expect(cpuInput).toHaveValue(value);
					}

					const writes: Request[] = [];
					const recordWrite = (request: Request) => {
						if (request.method() === 'PATCH' && new URL(request.url()).pathname === settingsPath) {
							writes.push(request);
						}
					};
					page.on('request', recordWrite);
					try {
						await cpuInput.fill('-0.5');
						await page.getByRole('button', { name: 'Save', exact: true }).first().click();
						await expect(
							page.getByText('Please check the form for errors.', { exact: true })
						).toBeVisible();
						expect(writes).toHaveLength(0);
						await page.reload();
						await limits.click();
						await expect(cpuInput).toHaveValue(values[values.length - 1]);
					} finally {
						page.off('request', recordWrite);
					}
				} finally {
					const restored = await page.request.patch(settingsPath, { data: originalSettings });
					expect(restored.ok()).toBeTruthy();
				}
			}
		);

		test('should update and save the trivy network mode including auto', async ({ page }) => {
			await openLocalSettings(page, 'security');

			const trivyNetworkTrigger = page.locator('#trivyNetwork');
			await expect(trivyNetworkTrigger).toBeVisible();

			const originalValue = ((await trivyNetworkTrigger.textContent()) || '').trim();
			const updatedValue = originalValue.includes('bridge') ? 'Auto' : 'bridge';

			try {
				await selectSettingOption(page, trivyNetworkTrigger, updatedValue);
				await expect(trivyNetworkTrigger).toContainText(updatedValue);

				const saveButton = page.getByRole('button', { name: 'Save', exact: true }).first();
				await expect(saveButton).toBeEnabled();

				const responsePromise = page.waitForResponse((response) => {
					const request = response.request();
					if (request.method() !== 'PATCH') return false;
					const url = new URL(response.url());
					return url.pathname === `/api/agents/${LOCAL_ENV_ID}/settings`;
				});

				await saveButton.click();
				const response = await responsePromise;
				expect(response.ok()).toBeTruthy();

				await page.reload();
				await expect(page.locator('#trivyNetwork')).toContainText(updatedValue);
			} finally {
				if (!page.isClosed()) {
					const currentValue = ((await page.locator('#trivyNetwork').textContent()) || '').trim();
					if (!currentValue.includes(originalValue)) {
						await selectSettingOption(page, page.locator('#trivyNetwork'), originalValue);
						await saveAndWaitForPatch(page, `/api/agents/${LOCAL_ENV_ID}/settings`);
					}
				}
			}
		});
	});
});

test.describe('Environment filter', () => {
	const localEnvironment = {
		id: '0',
		name: 'Local Test',
		apiUrl: 'unix:///var/run/docker.sock',
		status: 'online',
		enabled: true
	};

	const remoteEnvironment = {
		id: 'remote-switch-test',
		name: 'Remote Test',
		apiUrl: 'agent://remote-switch-test',
		status: 'online',
		enabled: true
	};

	function paginated<T>(data: T[]) {
		return {
			success: true,
			data,
			counts: {
				runningContainers: data.length,
				stoppedContainers: 0,
				totalContainers: data.length
			},
			pagination: {
				totalPages: 1,
				totalItems: data.length,
				currentPage: 1,
				itemsPerPage: 20,
				grandTotalItems: data.length
			}
		};
	}

	function containerSummary(id: string, name: string) {
		return {
			id,
			names: [name],
			image: 'nginx:latest',
			imageId: `sha256:${id}`,
			command: 'nginx',
			created: 1_700_000_000,
			labels: {},
			state: 'running',
			status: 'Up 5 minutes',
			ports: [],
			hostConfig: { networkMode: 'default' },
			networkSettings: { networks: {} },
			mounts: []
		};
	}

	function containerDetails(id: string, name: string) {
		return {
			id,
			name,
			image: 'nginx:latest',
			imageId: `sha256:${id}`,
			created: '2026-01-01T00:00:00Z',
			state: {
				status: 'running',
				running: true,
				startedAt: '2026-01-01T00:00:00Z',
				finishedAt: ''
			},
			config: {},
			hostConfig: { networkMode: 'default' },
			networkSettings: { networks: {} },
			ports: [],
			mounts: [],
			labels: {},
			redeployDisabled: false
		};
	}

	async function mockEnvironmentCatalog(page: Page) {
		await patchUserPreferences(page, { tablePreferences: { 'arcane-container-table': {} } });
		await page.context().route(/\/api\/agents(?:\?.*)?$/, async (route) => {
			await route.fulfill({
				status: 200,
				contentType: 'application/json',
				body: JSON.stringify(paginated([localEnvironment, remoteEnvironment]))
			});
		});
		await page.context().route(/\/api\/auth\/bootstrap(?:\?.*)?$/, async (route) => {
			const response = await route.fetch();
			const body = await response.json();
			await route.fulfill({
				response,
				json: {
					...body,
					data: {
						...body.data,
						environments: paginated([localEnvironment, remoteEnvironment])
					}
				}
			});
		});
		await page.context().route(/\/api\/stream(?:\?.*)?$/, async (route) => {
			const channels =
				new URL(route.request().url()).searchParams.get('channels')?.split(',') ?? [];
			const timestamp = new Date().toISOString();
			await route.fulfill({
				status: 200,
				contentType: 'text/event-stream',
				body: channels.includes('environments')
					? `data: ${JSON.stringify({
							channel: 'environments',
							environment: {
								type: 'snapshot',
								environments: [localEnvironment, remoteEnvironment],
								timestamp
							},
							timestamp
						})}\n\n`
					: ''
			});
		});
		await page
			.context()
			.route(/\/api\/agents\/(?:0|remote-switch-test)\/settings$/, async (route) => {
				if (route.request().method() !== 'GET') {
					await route.continue();
					return;
				}
				await route.fulfill({
					status: 200,
					contentType: 'application/json',
					body: JSON.stringify({ settings: [], runtime: {}, readOnly: false })
				});
			});
	}

	async function filterToRemoteEnvironment(page: Page) {
		await page.getByTestId('facet-agent-trigger').click();
		await page.getByTestId(`facet-agent-option-${remoteEnvironment.id}`).click();
	}

	test.describe('Environment filter isolation', () => {
		test('clears local rows and stats targets while the remote response is delayed', async ({
			page
		}) => {
			let releaseRemote!: () => void;
			const remoteGate = new Promise<void>((resolve) => {
				releaseRemote = resolve;
			});
			let markRemoteStarted!: () => void;
			const remoteStarted = new Promise<void>((resolve) => {
				markRemoteStarted = resolve;
			});
			let remoteMarked = false;
			const websocketPaths: string[] = [];

			await mockEnvironmentCatalog(page);
			await page
				.context()
				.route(/\/api\/agents\/[^/]+\/containers(?:\?.*)?$/, async (route: Route) => {
					const pathname = new URL(route.request().url()).pathname;
					if (pathname === '/api/agents/remote-switch-test/containers') {
						if (!remoteMarked) {
							remoteMarked = true;
							markRemoteStarted();
						}
						await remoteGate;
						await route.fulfill({
							status: 200,
							contentType: 'application/json',
							body: JSON.stringify(
								paginated([containerSummary('remote-b-id', 'remote-b-container')])
							)
						});
						return;
					}
					await route.fulfill({
						status: 200,
						contentType: 'application/json',
						body: JSON.stringify(paginated([containerSummary('local-a-id', 'local-a-container')]))
					});
				});
			page.on('websocket', (socket) => websocketPaths.push(new URL(socket.url()).pathname));

			await page.goto('/containers');
			await expect(
				page.getByRole('link', { name: 'local-a-container', exact: true })
			).toBeVisible();

			try {
				await filterToRemoteEnvironment(page);
				await remoteStarted;
				await expect(
					page.getByRole('link', { name: 'local-a-container', exact: true })
				).toHaveCount(0);
				await page.waitForTimeout(200);
				expect(websocketPaths).not.toContain(
					'/api/agents/remote-switch-test/ws/containers/local-a-id/stats'
				);
			} finally {
				releaseRemote();
			}

			await expect(
				page.getByRole('link', { name: 'remote-b-container', exact: true })
			).toBeVisible();
			await expect(page.getByRole('link', { name: 'local-a-container', exact: true })).toHaveCount(
				0
			);
		});

		test('does not restore local rows when the remote request fails', async ({
			page,
			pageErrorGuard
		}) => {
			pageErrorGuard.allow('remote unavailable');
			await mockEnvironmentCatalog(page);
			await page
				.context()
				.route(/\/api\/agents\/[^/]+\/containers(?:\?.*)?$/, async (route: Route) => {
					const pathname = new URL(route.request().url()).pathname;
					if (pathname === '/api/agents/remote-switch-test/containers') {
						await route.fulfill({
							status: 503,
							contentType: 'application/json',
							body: JSON.stringify({ success: false, message: 'remote unavailable' })
						});
						return;
					}
					await route.fulfill({
						status: 200,
						contentType: 'application/json',
						body: JSON.stringify(paginated([containerSummary('local-a-id', 'local-a-container')]))
					});
				});

			await page.goto('/containers');
			await expect(
				page.getByRole('link', { name: 'local-a-container', exact: true })
			).toBeVisible();
			const failedRemoteRequest = page.waitForResponse((response) => {
				return (
					new URL(response.url()).pathname === '/api/agents/remote-switch-test/containers' &&
					response.status() === 503
				);
			});
			await filterToRemoteEnvironment(page);
			await failedRemoteRequest;
			await expect(page.getByRole('link', { name: 'local-a-container', exact: true })).toHaveCount(
				0
			);
		});

		test('remounts same-route details and navigates to the unwrapped redeployed container id', async ({
			page
		}) => {
			const detailsById = {
				'route-a': containerDetails('route-a', 'Route A Container'),
				'route-b': containerDetails('route-b', 'Route B Container'),
				'route-redeployed': containerDetails('route-redeployed', 'Redeployed Container')
			};

			await page.context().route(/\/api\/agents\/0\/settings$/, async (route) => {
				await route.fulfill({
					status: 200,
					contentType: 'application/json',
					body: JSON.stringify({ settings: [], runtime: {}, readOnly: false })
				});
			});
			await page.context().route(/\/api\/agents\/0\/containers\/([^/?]+)$/, async (route) => {
				const id = decodeURIComponent(
					new URL(route.request().url()).pathname.split('/').pop() ?? ''
				);
				const details = detailsById[id as keyof typeof detailsById];
				await route.fulfill({
					status: details ? 200 : 404,
					contentType: 'application/json',
					body: JSON.stringify(
						details ? { success: true, data: details } : { success: false, message: 'not found' }
					)
				});
			});
			await page
				.context()
				.route(/\/api\/agents\/0\/containers\/route-b\/redeploy$/, async (route) => {
					await route.fulfill({
						status: 200,
						contentType: 'application/json',
						body: JSON.stringify({ success: true, data: detailsById['route-redeployed'] })
					});
				});

			await page.goto('/containers/route-a?env=0');
			await expect(page.getByRole('heading', { name: 'Route A Container' })).toBeVisible();
			await page.getByRole('tab', { name: 'Logs' }).click();
			await expect(page.getByRole('tab', { name: 'Logs' })).toHaveAttribute(
				'aria-selected',
				'true'
			);

			await page.evaluate(() => {
				const link = document.createElement('a');
				link.id = 'same-route-navigation';
				link.href = '/containers/route-b?env=0';
				link.textContent = 'navigate';
				document.body.append(link);
			});
			await page.locator('#same-route-navigation').click();
			await expect(page).toHaveURL(
				(url) =>
					url.pathname === '/containers/route-b' &&
					url.searchParams.get('env') === '0' &&
					url.searchParams.get('tab') === 'overview'
			);
			await expect(page.getByRole('heading', { name: 'Route B Container' })).toBeVisible();
			await expect(page.getByRole('tab', { name: 'Overview' })).toHaveAttribute(
				'aria-selected',
				'true'
			);

			await page.getByRole('button', { name: 'More actions', exact: true }).click();
			await page.getByRole('menuitem', { name: 'Redeploy', exact: true }).click();
			const dialog = page.getByRole('dialog');
			await dialog.getByRole('button', { name: 'Redeploy', exact: true }).click();
			await expect(page).toHaveURL(
				(url) =>
					url.pathname === '/containers/route-redeployed' &&
					url.searchParams.get('env') === '0' &&
					url.searchParams.get('tab') === 'overview'
			);
			await expect(page.getByRole('heading', { name: 'Redeployed Container' })).toBeVisible();
		});
	});
});

test.describe('Agents', () => {
	const ROUTES = {
		environments: '/agents'
	};

	async function openNewEnvironmentSheet(page: Page) {
		await page.goto(ROUTES.environments);
		await page.waitForLoadState('load');

		const addButton = page.getByRole('button', { name: 'Add Agent', exact: true });
		await expect(addButton).toBeVisible();
		await addButton.click();

		await expect(page.getByText('Create New Agent')).toBeVisible();
		await expect(page.getByText('Agent connects outbound to the manager.')).toBeVisible();
	}

	test.describe('Agent Environment', () => {
		test('should require a name before creating an agent environment', async ({ page }) => {
			await openNewEnvironmentSheet(page);
			let createRequests = 0;

			await page.route('**/api/agents', async (route) => {
				if (route.request().method() === 'POST') {
					createRequests += 1;
				}
				await route.continue();
			});

			await page.getByRole('button', { name: 'Generate Agent Configuration', exact: true }).click();
			await expect.poll(() => createRequests).toBe(0);
		});

		test('should create an agent environment and show deployment snippets', async ({
			page,
			registerCleanup
		}) => {
			const environmentName = `agent-${Date.now().toString().slice(-6)}`;
			let createdEnvironmentId = null as string | null;
			const environmentIds = new Set<string>();
			registerCleanup(() => removeCreatedEnvironments(page, environmentIds, environmentName));
			const agentSettingsRequests: string[] = [];
			page.on('request', (request) => {
				if (!createdEnvironmentId) return;
				const pathname = new URL(request.url()).pathname;
				const [, , , scope = '', ...rest] = pathname.split('/');
				const suffix = rest.join('/');
				if (
					pathname.startsWith('/api/agents/') &&
					decodeURIComponent(scope).split(',').includes(createdEnvironmentId) &&
					(suffix === 'settings' || suffix === 'settings/public')
				) {
					agentSettingsRequests.push(pathname);
				}
			});

			await page.route('**/api/agents', async (route) => {
				if (route.request().method() === 'POST') {
					const response = await route.fetch();
					const environment = await readApiData<{ id: string }>(
						response,
						'Create agent environment'
					);
					createdEnvironmentId = environment.id;
					environmentIds.add(environment.id);
					await route.fulfill({ response });
					return;
				}

				await route.continue();
			});

			await openNewEnvironmentSheet(page);

			await page.getByPlaceholder('Remote Docker Host').fill(environmentName);
			const submitButton = page.getByRole('button', {
				name: 'Generate Agent Configuration',
				exact: true
			});
			await submitButton.click();

			const sheetTitle = page.locator('[data-slot="sheet-title"]');
			await expect(sheetTitle).toContainText('Agent Created');
			await expect(
				page.getByText('Arcane Agent - connects outbound to manager', { exact: true })
			).toBeVisible();
			await expect(page.getByText('Enrollment Token', { exact: true })).toBeVisible();
			await expect(page.getByText('Docker Run Command', { exact: true })).toBeVisible();
			await expect(page.getByText('Docker Compose', { exact: true })).toBeVisible();

			const snippetBlocks = page.locator('pre code').filter({ hasText: 'ARCANE_AGENT=true' });
			await expect(snippetBlocks.first()).toBeVisible();

			const dockerRunSnippet = snippetBlocks.first();
			await expect(dockerRunSnippet).toContainText('arcane-agent');
			await expect(dockerRunSnippet).not.toContainText('-p 3553:3553');

			await page.getByRole('button', { name: 'Done', exact: true }).click();

			await expect(page.getByRole('button', { name: environmentName, exact: true })).toBeVisible();
			const environmentRow = page.locator('tr').filter({
				has: page.getByRole('button', { name: environmentName, exact: true })
			});
			await expect(environmentRow.getByText('agent://agent-').first()).toBeVisible();
			await expect(environmentRow.getByText('Agent', { exact: true })).toBeVisible();

			await page.getByRole('button', { name: environmentName, exact: true }).click();
			if (createdEnvironmentId) {
				await expect(page).toHaveURL(new RegExp(`/agents/${createdEnvironmentId}`));
			}

			await expect(page.getByText(/^agent:\/\/agent-/).first()).toBeVisible();
			// A new agent environment waits for its agent, and the connection view opens by default.
			await expect(page.getByText('Connecting', { exact: true })).toBeVisible();
			await expect(page.getByRole('heading', { name: 'Security', exact: true })).toBeVisible();
			await expect(
				page.getByRole('tab', { name: 'Connection & Agent', exact: true })
			).toHaveAttribute('data-state', 'active');
			expect(agentSettingsRequests).toEqual([]);
		});
	});
});
