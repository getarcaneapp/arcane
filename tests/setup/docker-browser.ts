import { expect } from 'playwright/test';
import type { TestProject } from 'vite-plus/test/node';
import { execFileSync, spawnSync } from 'node:child_process';
import { mkdirSync, writeFileSync } from 'node:fs';
import { createRequire } from 'node:module';
import path from 'node:path';
import { baseURL, reportDirectory } from '../utils/report';

export default async function dockerBrowserSetup(project: TestProject) {
	if (
		process.env.PLAYWRIGHT_DOCKER_BROWSER === '0' ||
		project.vitest.projects.every((candidate) => candidate.name === 'cli') ||
		(process.platform !== 'linux' && process.env.PLAYWRIGHT_DOCKER_BROWSER !== '1')
	)
		return;
	const version = createRequire(import.meta.url)('playwright/package.json').version as string;
	const imageRepository =
		process.env.PLAYWRIGHT_DOCKER_IMAGE_REPOSITORY || 'mcr.microsoft.com/playwright';
	const name = `arcane-e2e-browser-${process.pid}-${Date.now()}`;
	let created = false;
	const cleanup = () => {
		if (created) {
			const directory = path.join(reportDirectory, 'browser');
			try {
				mkdirSync(directory, { recursive: true });
				const logs = spawnSync('docker', ['logs', name], {
					encoding: 'utf8',
					maxBuffer: 4 * 1024 * 1024
				});
				writeFileSync(path.join(directory, 'logs.txt'), `${logs.stdout ?? ''}${logs.stderr ?? ''}`);
				if (logs.error || logs.status !== 0)
					throw new Error(`Capture browser logs: ${logs.error ?? logs.stderr}`);
				writeFileSync(
					path.join(directory, 'state.json'),
					execFileSync('docker', ['inspect', '--format', '{{json .State}}', name], {
						encoding: 'utf8'
					})
				);
			} finally {
				execFileSync('docker', ['rm', '-f', name], { stdio: 'pipe' });
			}
		}
	};
	try {
		// Docker changes host interfaces throughout these tests. Keep browsers on their own bridge.
		execFileSync(
			'docker',
			[
				'run',
				'-d',
				'--name',
				name,
				'--init',
				'--ipc=host',
				'--network',
				'bridge',
				'--publish',
				'127.0.0.1::4444',
				'--add-host',
				'host.docker.internal:host-gateway',
				`${imageRepository}:v${version}-noble`,
				'npx',
				'-y',
				`playwright@${version}`,
				'run-server',
				'--port',
				'4444',
				'--host',
				'0.0.0.0'
			],
			{ encoding: 'utf8', timeout: 120_000 }
		);
		created = true;
		const appPort = new URL(baseURL).port || '80';
		execFileSync('docker', [
			'exec',
			'-d',
			name,
			'node',
			'-e',
			`const net = require('node:net');
			net.createServer((client) => {
				const app = net.connect(${appPort}, 'host.docker.internal');
				client.pipe(app).pipe(client);
				client.on('error', () => app.destroy());
				app.on('error', () => client.destroy());
			}).listen(${appPort}, 'localhost');`
		]);
		const address = execFileSync('docker', ['port', name, '4444/tcp'], {
			encoding: 'utf8'
		}).trim();
		expect(address).toMatch(/^127\.0\.0\.1:\d+$/);
		await expect
			.poll(
				async () => {
					try {
						return (await fetch(`http://${address}/`, { signal: AbortSignal.timeout(2000) })).ok;
					} catch {
						return false;
					}
				},
				{ timeout: 90_000, message: 'Playwright browser server must be ready' }
			)
			.toBe(true);
		project.provide('browserEndpoint', `ws://${address}/`);
		console.log(`Playwright browser server ready: ${name}`);
	} catch (error) {
		try {
			cleanup();
		} catch (cleanupError) {
			throw new AggregateError([error, cleanupError], 'Browser setup and cleanup failed');
		}
		throw error;
	}
	return cleanup;
}
