import path from 'node:path';
import { devices } from 'playwright';
import { defineConfig } from 'vite-plus';
import { authStateFile, reportDirectory } from './utils/report';

const ci = !!process.env.CI;
const shared = {
	testTimeout: 30_000,
	hookTimeout: 180_000,
	retry: ci ? 2 : 0
};
const chromiumContext = {
	contextOptions: { ...devices['Desktop Chrome'], storageState: authStateFile }
};
// Specs grouped into later phases to avoid cross-file Docker count, remote-agent, or global-state races.
const group1Specs = ['spec/projects.spec.ts', 'spec/backups.spec.ts'];
const group2Specs = ['spec/containers.spec.ts', 'spec/customize.spec.ts'];
const group3Specs = ['spec/environments.spec.ts', 'spec/permissions.spec.ts'];
const group4Specs = ['spec/backup-restore.spec.ts'];
const responsive = {
	...shared,
	include: ['spec/responsive.spec.ts'],
	sequence: { groupOrder: 0 }
};

// fmt/lint config lives in the root vite.config.ts (Vite+ resolves them from the workspace root).
export default defineConfig({
	test: {
		globalSetup: [
			'./setup/docker-browser.ts',
			'./setup/global-setup.ts',
			'./setup/auth.setup.ts',
			'./setup/gitops.setup.ts'
		],
		fileParallelism: true,
		maxWorkers: 3,
		allowOnly: !ci,
		bail: ci ? 20 : 0,
		reporters: [
			'./utils/compose-reporter.ts',
			'default',
			['html', { outputDir: path.join(reportDirectory, 'html') }],
			[
				'junit',
				{
					outputFile: path.join(
						reportDirectory,
						path.basename(process.env.E2E_JUNIT_OUTPUT_FILE || 'junit.xml')
					)
				}
			],
			...(ci ? ['github-actions', './utils/flaky-reporter.ts'] : [])
		],
		projects: [
			{
				test: {
					...shared,
					name: 'chromium',
					include: ['spec/*.spec.ts'],
					exclude: [
						'spec/cli.spec.ts',
						'spec/responsive.spec.ts',
						'spec/accessibility.spec.ts',
						...group1Specs,
						...group2Specs,
						...group3Specs,
						...group4Specs
					],
					sequence: { groupOrder: 0 },
					provide: chromiumContext
				}
			},
			{
				test: {
					...shared,
					name: 'chromium-projects',
					include: group1Specs,
					sequence: { groupOrder: 1 },
					provide: chromiumContext
				}
			},
			{
				test: {
					...shared,
					name: 'chromium-lifecycle',
					include: group2Specs,
					sequence: { groupOrder: 2 },
					provide: chromiumContext
				}
			},
			{
				test: {
					...shared,
					name: 'chromium-agents',
					include: group3Specs,
					sequence: { groupOrder: 3 },
					provide: chromiumContext
				}
			},
			{
				test: {
					...shared,
					name: 'chromium-restore',
					include: group4Specs,
					sequence: { groupOrder: 4 },
					provide: chromiumContext
				}
			},
			{
				test: {
					...responsive,
					name: 'mobile-chromium',
					provide: {
						contextOptions: { ...devices['Pixel 7'], storageState: authStateFile }
					}
				}
			},
			{
				test: {
					...responsive,
					name: 'tablet-chromium',
					provide: {
						contextOptions: {
							...devices['Desktop Chrome'],
							viewport: { width: 900, height: 1180 },
							storageState: authStateFile
						}
					}
				}
			},
			{
				test: {
					...shared,
					name: 'accessibility',
					include: ['spec/accessibility.spec.ts'],
					sequence: { groupOrder: 0 },
					provide: {
						contextOptions: {
							...devices['Desktop Chrome'],
							storageState: { cookies: [], origins: [] }
						}
					}
				}
			},
			{
				test: {
					...shared,
					name: 'cli',
					include: ['spec/cli.spec.ts']
				}
			}
		]
	}
});
