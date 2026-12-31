import { execFileSync } from 'child_process';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

import { baseURL, captureComposeDiagnostics, composeFile } from '../utils/report';
import globalTeardown from './global-teardown';

const __filename = fileURLToPath(import.meta.url);
const __dirname = path.dirname(__filename);

function ensureProjectsDirIsContainerWritable(projectsDir: string) {
	fs.mkdirSync(projectsDir, { recursive: true });

	try {
		fs.accessSync(projectsDir, fs.constants.R_OK | fs.constants.W_OK | fs.constants.X_OK);
		fs.chmodSync(projectsDir, 0o777);
		return;
	} catch (error) {
		console.warn('Projects directory is not writable by the test runner, fixing permissions:', error);
	}

	execFileSync(
		'docker',
		[
			'run',
			'--rm',
			'-v',
			`${projectsDir}:/projects`,
			'public.ecr.aws/docker/library/alpine:3.20',
			'sh',
			'-c',
			'chmod -R 777 /projects'
		],
		{ stdio: 'inherit' }
	);
}

function rusticImage() {
	const source = fs.readFileSync(path.resolve(__dirname, '../../../backend/pkg/rustic/image.go'), 'utf8');
	const image = /DefaultImage\s*=\s*"([^"]+)"/.exec(source)?.[1];
	if (!image) throw new Error('rustic.DefaultImage not found in backend/pkg/rustic/image.go');
	return image;
}

async function globalSetup() {
	console.log('\nStarting global setup...');

	const projectsDir = path.resolve(__dirname, 'projects');

	try {
		ensureProjectsDirIsContainerWritable(projectsDir);
		const staticProjectDir = path.join(projectsDir, 'test-project-static');
		fs.accessSync(path.join(staticProjectDir, 'compose.yaml'), fs.constants.R_OK);
		const staticEnvFile = path.join(staticProjectDir, '.env');
		fs.writeFileSync(staticEnvFile, '', { flag: 'a' });
		for (const image of [
			'public.ecr.aws/docker/library/busybox:1.37',
			'public.ecr.aws/docker/library/alpine:3.20',
			'public.ecr.aws/nginx/nginx:stable-alpine',
			'ghcr.io/getarcaneapp/tools:latest',
			rusticImage()
		]) {
			try {
				execFileSync('docker', ['image', 'inspect', image], { stdio: 'ignore' });
			} catch {
				const source = image === 'ghcr.io/getarcaneapp/tools:latest' ? 'getarcaneapp/tools:latest' : image;
				for (let attempt = 1; ; attempt++) {
					try {
						execFileSync('docker', ['pull', source], { stdio: 'inherit' });
						if (source !== image) execFileSync('docker', ['tag', source, image], { stdio: 'inherit' });
						break;
					} catch (error) {
						if (attempt === 5) throw error;
						await new Promise((resolve) => setTimeout(resolve, attempt * 2000));
					}
				}
			}
		}
		console.log('Building and starting Docker containers...');
		execFileSync('docker', ['compose', '-f', composeFile, 'up', '-d', '--build'], {
			stdio: 'inherit'
		});
		console.log('Docker containers are up.');
	} catch (error) {
		captureComposeDiagnostics(composeFile);
		console.error('Failed to start Docker containers:', error);
		throw error;
	}

	console.log(`Waiting for server at ${baseURL}...`);

	const deadline = Date.now() + 120_000;
	let ready = false;
	while (Date.now() < deadline) {
		try {
			const remainingMs = Math.max(1, deadline - Date.now());
			const response = await fetch(new URL('/api/health', baseURL), {
				signal: AbortSignal.timeout(Math.min(2000, remainingMs))
			});
			if (response.ok) {
				console.log('Server is ready!');
				ready = true;
				break;
			}
		} catch {
			// Ignore connection errors
		}
		const sleepMs = Math.min(250, Math.max(0, deadline - Date.now()));
		if (sleepMs > 0) {
			await new Promise((resolve) => setTimeout(resolve, sleepMs));
		}
	}

	if (!ready) {
		captureComposeDiagnostics(composeFile);
		throw new Error(`Server at ${baseURL} did not become ready in time.`);
	}

	console.log('Global setup complete.\n');
	return globalTeardown;
}

export default globalSetup;
