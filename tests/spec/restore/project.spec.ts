import path from 'node:path';
import { fileURLToPath } from 'node:url';

import { expect, test, type Page } from '../../fixtures/test.fixture';
import {
	createDestinationViaApi,
	deleteDestinationViaApi,
	mutate,
	readManifest,
	runInSource,
	seedFixture,
	waitForCompletion,
	withoutMtime
} from '../../utils/backup.util';
import { readApiData, removeApiResource, waitForActivity } from '../../utils/fetch.util';

type SnapshotRecord = {
	id: string;
	status: string;
	error?: string;
	localSnapshotId?: string;
	remoteSnapshotId?: string;
};

const PROJECTS_DIR = fileURLToPath(new URL('../../setup/projects/', import.meta.url));

const PROJECT_COMPOSE = `services:
  app:
    image: public.ecr.aws/docker/library/busybox:1.37
    command: ['sh', '-c', 'trap exit TERM; sleep 3600 & wait']
    stop_grace_period: 1s
    volumes:
      - data:/data

volumes:
  data: {}
`;

test.describe.concurrent('Project backup and restore', () => {
	type CreatedProject = { id: string; path: string };

	async function createProject(page: Page, name: string): Promise<CreatedProject> {
		const project = await readApiData<CreatedProject>(
			await page.request.post('/api/agents/0/projects', {
				multipart: {
					project: JSON.stringify({ name, composeContent: PROJECT_COMPOSE }),
					manifest: JSON.stringify({ fileChanges: [] })
				}
			}),
			`Create project ${name}`
		);
		const deploy = await page.request.post(`/api/agents/0/projects/${project.id}/deploy?action=up`, {
			timeout: 180_000
		});
		const lines = (await deploy.text()).trim().split('\n');
		expect(lines.at(-1), lines.join('\n')).toContain('"done":true');
		return project;
	}

	async function dataVolume(page: Page, projectId: string) {
		const options = await readApiData<{ volumes: { key: string; name: string }[] }>(
			await page.request.get(`/api/agents/0/projects/${projectId}/backup-options`),
			`Backup options for ${projectId}`
		);
		const volume = options.volumes.find(({ key }) => key === 'data')?.name;
		expect(volume, JSON.stringify(options.volumes)).toBeTruthy();
		return volume as string;
	}

	function fixtureDir(project: CreatedProject) {
		return path.join(PROJECTS_DIR, path.basename(project.path), 'fixture');
	}

	async function backup(page: Page, projectId: string, data: Record<string, unknown>) {
		const created = await readApiData<SnapshotRecord>(
			await page.request.post(`/api/agents/0/projects/${projectId}/backups`, {
				data: { stopContainers: false, ...data },
				timeout: 180_000
			}),
			`Back up project ${projectId}`
		);
		return waitForCompletion(
			async () =>
				readApiData<SnapshotRecord>(
					await page.request.get(`/api/agents/0/projects/${projectId}/backups/${created.id}`),
					`Read project backup ${created.id}`
				),
			'project backup'
		);
	}

	async function restore(page: Page, projectId: string, backupId: string, data: Record<string, unknown>) {
		const started = await readApiData<{ activityId: string }>(
			await page.request.post(`/api/agents/0/projects/${projectId}/backups/${backupId}/restore`, {
				data,
				timeout: 180_000
			}),
			`Restore project backup ${backupId}`
		);
		await waitForActivity(page, started.activityId, 180_000);
	}

	async function removeProject(page: Page, project: CreatedProject) {
		await runInSource(path.dirname(fixtureDir(project)), 'rm -rf fixture');
		const projectId = project.id;
		const backups = await readApiData<SnapshotRecord[]>(
			await page.request.get(`/api/agents/0/projects/${projectId}/backups`, {
				params: { limit: '100' }
			}),
			`List project backups for ${projectId}`
		);
		for (const entry of backups) {
			await removeApiResource(page, `/api/agents/0/projects/${projectId}/backups/${entry.id}`);
		}
		await removeApiResource(page, `/api/agents/0/projects/${projectId}`, {
			data: { removeVolumes: true }
		});
	}

	test(
		'restores files and volumes in place and as a new project from a local backup',
		{ timeout: 300_000 },
		async ({ page }) => {
			const name = `e2e-project-local-${Date.now()}`;
			const projects: CreatedProject[] = [];
			try {
				const project = await createProject(page, name);
				projects.push(project);
				const files = fixtureDir(project);
				const volume = await dataVolume(page, project.id);
				const [originalFiles, originalVolume] = await Promise.all([seedFixture(files), seedFixture(volume)]);

				const snapshot = await backup(page, project.id, { destination: 'local' });
				expect(snapshot.localSnapshotId).toBeTruthy();

				await Promise.all([mutate(files), mutate(volume)]);
				await restore(page, project.id, snapshot.id, { files: true, redeploy: false });
				const [restoredFiles, restoredVolume] = await Promise.all([readManifest(files), readManifest(volume)]);
				expect(restoredFiles).toEqual(originalFiles);
				expect(withoutMtime(restoredVolume, ['.'])).toEqual(withoutMtime(originalVolume, ['.']));

				const copy = await readApiData<CreatedProject>(
					await page.request.post(`/api/agents/0/projects/${project.id}/backups/${snapshot.id}/restore-as-new`, {
						data: { name: `${name}-copy`, start: false },
						timeout: 180_000
					}),
					'Restore project as new'
				);
				projects.push(copy);
				const copyVolume = await dataVolume(page, copy.id);
				const [copiedFiles, copiedVolume] = await Promise.all([
					readManifest(fixtureDir(copy)),
					readManifest(copyVolume)
				]);
				expect(copiedFiles).toEqual(originalFiles);
				expect(withoutMtime(copiedVolume, ['.'])).toEqual(withoutMtime(originalVolume, ['.']));
			} finally {
				for (const created of projects.reverse()) await removeProject(page, created);
			}
		}
	);

	test('restores only the selected volume from an S3 backup and redeploys', { timeout: 300_000 }, async ({ page }) => {
		const name = `e2e-project-s3-${Date.now()}`;
		const destination = await createDestinationViaApi(page);
		let project: CreatedProject | undefined;
		try {
			project = await createProject(page, name);
			const files = fixtureDir(project);
			const volume = await dataVolume(page, project.id);
			const [, originalVolume] = await Promise.all([seedFixture(files), seedFixture(volume)]);

			const snapshot = await backup(page, project.id, {
				destination: 's3',
				s3DestinationId: destination.id
			});
			expect(snapshot.remoteSnapshotId).toBeTruthy();

			const [mutatedFiles] = await Promise.all([mutate(files), mutate(volume)]);
			await restore(page, project.id, snapshot.id, {
				files: false,
				volumes: ['data'],
				redeploy: true
			});
			await expect
				.poll(
					async () =>
						(
							await readApiData<{ status: string }>(
								await page.request.get(`/api/agents/0/projects/${project?.id}`),
								'Read restored project'
							)
						).status,
					{ timeout: 60_000 }
				)
				.toBe('running');
			const [restoredFiles, restoredVolume] = await Promise.all([readManifest(files), readManifest(volume)]);
			expect(withoutMtime(restoredVolume, ['.'])).toEqual(withoutMtime(originalVolume, ['.']));
			expect(restoredFiles).toEqual(mutatedFiles);
		} finally {
			if (project) await removeProject(page, project);
			await deleteDestinationViaApi(page, destination.id);
		}
	});
});
