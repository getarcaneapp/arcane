import { execFileSync } from 'node:child_process';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

export const reportDirectory = fileURLToPath(new URL('../.report/', import.meta.url));
export const authStateFile = path.join(reportDirectory, 'auth', 'login.json');
export const baseURL = process.env.E2E_BASE_URL || 'http://localhost:3000';
export const composeFile = fileURLToPath(
	new URL(`../${process.env.COMPOSE_FILE || 'setup/compose.yaml'}`, import.meta.url)
);

export function captureComposeDiagnostics(composeFile: string) {
	const directory = path.join(reportDirectory, 'compose');
	fs.mkdirSync(directory, { recursive: true });
	for (const [name, args] of [
		['services', ['ps', '--all', '--format', 'json']],
		['logs', ['logs', '--no-color', '--timestamps', '--tail', '20000']]
	] as const) {
		try {
			const output = execFileSync('docker', ['compose', '-f', composeFile, ...args], {
				encoding: 'utf8',
				maxBuffer: 32 * 1024 * 1024,
				timeout: 10_000
			});
			fs.writeFileSync(path.join(directory, `${name}.txt`), output);
		} catch (error) {
			fs.writeFileSync(path.join(directory, `${name}.txt`), `Capture failed: ${String(error)}\n`);
			console.error(`Failed to capture Compose ${name}:`, error);
		}
	}
}
