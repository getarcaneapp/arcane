import type {
	WorkspaceFileChange,
	WorkspaceFileChange as WorkspaceFileChangeDto,
	WorkspaceFileEntry,
	WorkspaceFileEntry as WorkspaceFileDto
} from '@getarcaneapp/types';
import { toast } from 'svelte-sonner';

import type { CodeLanguage } from '#lib/components/code-editor/analysis/types.js';
import { m } from '#lib/paraglide/messages.js';
import { tryCatch, trySync } from '#lib/utils/try-catch.js';

export interface WorkspaceDisplayEntry extends Omit<
	WorkspaceFileDto,
	'editable' | 'isSymlink' | 'modTime' | 'readOnlyReason'
> {
	modTime?: string;
	editable?: boolean;
	isSymlink?: boolean;
	readOnlyReason?: NonNullable<WorkspaceFileEntry['readOnlyReason']> | 'restore_pending';
	content?: string;
	mimeType?: string;
	protected?: boolean;
	locked?: boolean;
	pending?: boolean;
}

export type WorkspaceDisplayFileChange = Omit<WorkspaceFileChangeDto, 'operation'> & {
	operation: WorkspaceFileChange['operation'] | 'restore_file';
};

export function buildWorkspaceMultipartUpdate<T extends WorkspaceDisplayFileChange>(
	draftChanges: T[],
	fileContents: Record<string, string>,
	loadedFileContents: Record<string, string>,
	stagedFiles: Record<string, File> = {},
	stagedUploadedText: Record<string, string> = {}
): { fileChanges: T[]; files: File[] } {
	const fileChanges = draftChanges
		.filter(
			(change, index) =>
				change.operation !== 'update_file' ||
				workspaceFileDisplayPath(draftChanges.slice(index + 1), change.relativePath) !== null
		)
		.map(({ uploadIndex: _uploadIndex, baselineIndex: _baselineIndex, ...change }) => ({ ...change }) as T);
	const files: File[] = [];
	const changedPaths = Object.keys(fileContents).filter(
		(relativePath) => fileContents[relativePath] !== loadedFileContents[relativePath]
	);
	const displayPaths = new Map(
		fileChanges.map((change, index) => [
			change,
			workspaceFileDisplayPath(fileChanges.slice(index + 1), change.relativePath)
		])
	);
	const displayPath = (change: T) => displayPaths.get(change) ?? null;

	const stageText = (change: T, content: string) => {
		change.uploadIndex = files.length;
		files.push(new File([content], workspaceFileBasename(change.relativePath), { type: 'text/plain' }));
	};

	// Stage the picked file verbatim while its content is untouched, so any
	// file — including binary — is stored byte-for-byte as uploaded. Text
	// uploads are compared against their own decoded bytes; a staged binary
	// replacement is always authoritative.
	const stageStagedFile = (change: T): boolean => {
		const relativePath = displayPath(change);
		if (relativePath === null) return false;
		const staged = stagedFiles[relativePath];
		if (!staged) return false;
		const uploaded = stagedUploadedText[relativePath];
		if (uploaded !== undefined) {
			const current = fileContents[relativePath];
			if (current !== undefined && current !== uploaded) return false;
		}
		change.uploadIndex = files.length;
		files.push(staged);
		return true;
	};

	for (const change of fileChanges) {
		if (
			(change.operation === 'create_file' || change.operation === 'update_file') &&
			change.uploadIndex === undefined
		) {
			stageStagedFile(change);
		}
	}

	for (const change of fileChanges) {
		if (change.operation === 'create_file' && change.uploadIndex === undefined) {
			const relativePath = displayPath(change);
			stageText(change, relativePath === null ? '' : (fileContents[relativePath] ?? ''));
		}
	}

	const reversedDraftChanges = draftChanges.toReversed();
	changedFiles: for (const relativePath of changedPaths) {
		let currentPath = relativePath;
		for (const change of reversedDraftChanges) {
			if (change.operation === 'delete' && workspaceFilePathMatches(currentPath, change.relativePath)) {
				continue changedFiles;
			}
			if (change.operation === 'create_file' && currentPath === change.relativePath) break;
			if (change.operation === 'rename' || change.operation === 'move') {
				const target = workspaceFileChangeTargetPath(change, change.relativePath);
				currentPath = remapWorkspaceFilePath(currentPath, target, change.relativePath);
			}
		}
		const changes = fileChanges.filter(
			(candidate) =>
				(candidate.operation === 'create_file' || candidate.operation === 'update_file') &&
				displayPath(candidate) === relativePath
		);
		if (changes.length === 0) {
			const change = { operation: 'update_file', relativePath } as T;
			fileChanges.push(change);
			displayPaths.set(change, relativePath);
			changes.push(change);
		}
		for (const change of changes) {
			if (change.uploadIndex === undefined) stageText(change, fileContents[relativePath] ?? '');
		}
	}

	for (const change of fileChanges) {
		if (change.operation === 'update_file' && change.uploadIndex === undefined) stageStagedFile(change);
	}

	// Every update also carries the content the draft was based on, so the
	// backend can reject a save that would overwrite a concurrent external
	// edit to the same file.
	appendWorkspaceBaselines(fileChanges, loadedFileContents, files, displayPath);

	return { fileChanges, files };
}

function appendWorkspaceBaselines<T extends WorkspaceDisplayFileChange>(
	fileChanges: T[],
	loadedFileContents: Record<string, string>,
	files: File[],
	displayPath: (change: T) => string | null
) {
	for (const change of fileChanges) {
		if (change.operation !== 'update_file') continue;
		const relativePath = displayPath(change);
		if (relativePath === null) continue;
		const baseline = loadedFileContents[relativePath];
		if (baseline === undefined) continue;
		change.baselineIndex = files.length;
		files.push(new File([baseline], workspaceFileBasename(change.relativePath), { type: 'text/plain' }));
	}
}

function normalizeWorkspaceRelativePath(relativePath: string): string {
	return relativePath.trim().replaceAll('\\', '/').split('/').filter(Boolean).join('/');
}

export function workspaceFileBasename(relativePath: string): string {
	const normalized = normalizeWorkspaceRelativePath(relativePath);
	const index = normalized.lastIndexOf('/');
	return index >= 0 ? normalized.slice(index + 1) : normalized;
}

export function workspaceFileParentPath(relativePath: string): string {
	const normalized = normalizeWorkspaceRelativePath(relativePath);
	const index = normalized.lastIndexOf('/');
	return index >= 0 ? normalized.slice(0, index) : '';
}

export function joinWorkspaceFilePath(parentPath: string, name: string): string {
	const parent = normalizeWorkspaceRelativePath(parentPath);
	return parent ? `${parent}/${name}` : name;
}

export function validateWorkspaceFileName(name: string): string | null {
	const trimmed = name.trim();
	if (!trimmed || trimmed === '.' || trimmed === '..') return null;
	if (trimmed.includes('/') || trimmed.includes('\\') || trimmed.includes('\0')) return null;
	return trimmed;
}

export function planWorkspaceFileCreate(
	existingPaths: ReadonlySet<string>,
	parentPath: string,
	name: string
): string | null {
	const normalizedName = validateWorkspaceFileName(name);
	if (!normalizedName) {
		toast.error(m.workspace_file_invalid_name());
		return null;
	}
	const relativePath = joinWorkspaceFilePath(parentPath, normalizedName);
	if (existingPaths.has(relativePath)) {
		toast.error(m.workspace_file_duplicate_name());
		return null;
	}
	return relativePath;
}

export function planWorkspaceFileRename(
	existingPaths: ReadonlySet<string>,
	relativePath: string,
	newName: string
): { newName: string; newPath: string } | null {
	const normalizedName = validateWorkspaceFileName(newName);
	if (!normalizedName) {
		toast.error(m.workspace_file_invalid_name());
		return null;
	}
	const newPath = joinWorkspaceFilePath(workspaceFileParentPath(relativePath), normalizedName);
	if (newPath !== relativePath && existingPaths.has(newPath)) {
		toast.error(m.workspace_file_duplicate_name());
		return null;
	}
	return { newName: normalizedName, newPath };
}

export function planWorkspaceFileMove(
	entry: Pick<WorkspaceDisplayEntry, 'isDirectory'> | undefined,
	existingPaths: ReadonlySet<string>,
	relativePath: string,
	newParentPath: string
): string | null {
	if (!entry || newParentPath === workspaceFileParentPath(relativePath)) return null;
	if (entry.isDirectory && newParentPath && workspaceFilePathMatches(newParentPath, relativePath)) {
		toast.error(m.workspace_file_invalid_move_destination());
		return null;
	}
	const newPath = joinWorkspaceFilePath(newParentPath, workspaceFileBasename(relativePath));
	if (newPath !== relativePath && existingPaths.has(newPath)) {
		toast.error(m.workspace_file_duplicate_name());
		return null;
	}
	return newPath;
}

export async function readWorkspaceUpload(
	file: File,
	maxFileSizeMb: number
): Promise<{ content?: string; binary: boolean; error?: string }> {
	if (file.size > maxFileSizeMb * 1024 * 1024)
		return { binary: false, error: m.workspace_upload_too_large({ maxFileSizeMb }) };

	const buffer = await tryCatch(file.arrayBuffer());
	if (buffer.error !== null) return { binary: true };
	const bytes = new Uint8Array(buffer.data);
	if (bytes.includes(0)) return { binary: true };
	const decoded = trySync(() => new TextDecoder('utf-8', { fatal: true }).decode(bytes));
	if (decoded.error !== null) return { binary: true };
	return { binary: false, content: decoded.data };
}

export function workspaceReadOnlyMessage(
	reason: NonNullable<WorkspaceFileEntry['readOnlyReason']> | undefined,
	maxFileSizeMb: number
): string {
	if (reason === 'binary') return m.workspace_binary_readonly();
	if (reason === 'too_large') return m.workspace_large_readonly({ maxFileSizeMb });
	if (reason === 'symlink') return m.workspace_symlink_readonly();
	if (reason === 'special') return m.workspace_special_readonly();
	if (reason === 'gitops_managed') return m.workspace_gitops_readonly();
	return m.workspace_readonly();
}

// Binary and oversized files are read-only in the editor but can still be renamed, moved, or deleted.
export function isWorkspaceEntryLocked(
	entry: Pick<WorkspaceDisplayEntry, 'isDirectory' | 'isSymlink' | 'mode' | 'editable' | 'readOnlyReason'>
): boolean {
	if (entry.isDirectory) return false;
	const modeType = entry.mode?.[0];
	if (entry.isSymlink || (!!modeType && modeType !== '-' && modeType !== 'd')) return true;
	return entry.editable === false && entry.readOnlyReason !== 'binary' && entry.readOnlyReason !== 'too_large';
}

export function workspaceFilePathMatches(relativePath: string, rootPath: string): boolean {
	return relativePath === rootPath || relativePath.startsWith(`${rootPath}/`);
}

export function remapWorkspaceFilePath(filePath: string, oldPath: string, newPath: string): string {
	return workspaceFilePathMatches(filePath, oldPath) ? `${newPath}${filePath.slice(oldPath.length)}` : filePath;
}

export function remapSelectedWorkspaceFileKey(selectedKey: string, oldPath: string, newPath: string): string | null {
	if (!selectedKey.startsWith('file:')) return null;
	const selectedPath = selectedKey.slice(5);
	if (!workspaceFilePathMatches(selectedPath, oldPath)) return null;
	return `file:${newPath}${selectedPath.slice(oldPath.length)}`;
}

export function isWorkspaceFileSelectionUnder(selectedKey: string, rootPath: string): boolean {
	return selectedKey.startsWith('file:') && workspaceFilePathMatches(selectedKey.slice(5), rootPath);
}

export function remapWorkspaceFileRecord<T>(
	record: Record<string, T>,
	oldPath: string,
	newPath: string
): Record<string, T> {
	return Object.fromEntries(
		Object.entries(record).map(([relativePath, value]) => [
			remapWorkspaceFilePath(relativePath, oldPath, newPath),
			value
		])
	);
}

export function removeWorkspaceFileRecord<T>(record: Record<string, T>, rootPath: string): Record<string, T> {
	return Object.fromEntries(
		Object.entries(record).filter(([relativePath]) => !workspaceFilePathMatches(relativePath, rootPath))
	);
}

const WORKSPACE_LANGUAGE_EXTENSIONS: Partial<Record<string, CodeLanguage>> = {
	yaml: 'yaml',
	yml: 'yaml',
	json: 'json',
	ini: 'ini',
	toml: 'toml',
	dockerfile: 'dockerfile',
	containerfile: 'dockerfile',
	sh: 'shell',
	bash: 'shell',
	zsh: 'shell',
	fish: 'shell',
	ts: 'typescript',
	tsx: 'typescript',
	mts: 'typescript',
	cts: 'typescript',
	js: 'javascript',
	jsx: 'javascript',
	mjs: 'javascript',
	cjs: 'javascript',
	md: 'markdown',
	markdown: 'markdown',
	mdx: 'markdown',
	container: 'systemd',
	pod: 'systemd',
	kube: 'systemd',
	network: 'systemd',
	volume: 'systemd',
	image: 'systemd',
	build: 'systemd',
	artifact: 'systemd'
};

export function workspaceFileLanguage(relativePath: string): CodeLanguage {
	const lower = relativePath.toLowerCase();
	const basename = workspaceFileBasename(lower);
	if (lower.endsWith('.env') || basename.startsWith('.env')) return 'env';
	const extension = lower.slice(lower.lastIndexOf('.') + 1);
	// These formats take precedence over the Dockerfile basename convention.
	if (['yaml', 'yml', 'json', 'toml'].includes(extension) && lower.includes('.')) {
		return WORKSPACE_LANGUAGE_EXTENSIONS[extension] ?? 'plaintext';
	}
	if (['dockerfile', 'containerfile'].includes(basename.split('.', 1)[0] ?? '')) return 'dockerfile';
	if (!lower.includes('.') || !Object.hasOwn(WORKSPACE_LANGUAGE_EXTENSIONS, extension)) return 'plaintext';
	return WORKSPACE_LANGUAGE_EXTENSIONS[extension] ?? 'plaintext';
}

const workspaceNameCollator = new Intl.Collator(undefined, { sensitivity: 'base' });

export function compareWorkspaceNames(a: string, b: string): number {
	return workspaceNameCollator.compare(a, b) || a.localeCompare(b);
}

function compareWorkspaceFileEntries(a: WorkspaceDisplayEntry, b: WorkspaceDisplayEntry): number {
	if (a.isDirectory !== b.isDirectory) return a.isDirectory ? -1 : 1;
	return compareWorkspaceNames(a.name, b.name);
}

export function groupWorkspaceFileEntries(entries: WorkspaceDisplayEntry[]) {
	const byParent = Map.groupBy(entries, (entry) => workspaceFileParentPath(entry.relativePath));
	for (const siblings of byParent.values()) siblings.sort(compareWorkspaceFileEntries);
	return byParent;
}

export type WorkspaceTreeRow = WorkspaceDisplayEntry & { depth: number; hasChildren: boolean };

export function flattenWorkspaceRows(
	byParent: Map<string, WorkspaceDisplayEntry[]>,
	openFolders: Record<string, boolean>,
	rootDepth = 0
): WorkspaceTreeRow[] {
	const result: WorkspaceTreeRow[] = [];
	const appendRows = (parentPath: string, depth: number) => {
		for (const entry of byParent.get(parentPath) ?? []) {
			result.push({ ...entry, depth, hasChildren: byParent.has(entry.relativePath) });
			if (entry.isDirectory && openFolders[entry.relativePath] === true) appendRows(entry.relativePath, depth + 1);
		}
	};
	appendRows('', rootDepth);
	return result;
}

function remapWorkspaceDisplayEntries(
	entries: Map<string, WorkspaceDisplayEntry>,
	relativePath: string,
	newPath: string
) {
	const remapped = new Map<string, WorkspaceDisplayEntry>();
	for (const [entryPath, current] of entries.entries()) {
		if (!workspaceFilePathMatches(entryPath, relativePath)) {
			remapped.set(entryPath, current);
			continue;
		}
		const movedPath = remapWorkspaceFilePath(entryPath, relativePath, newPath);
		remapped.set(movedPath, {
			...current,
			path: movedPath,
			relativePath: movedPath,
			name: workspaceFileBasename(movedPath),
			pending: true
		});
	}
	entries.clear();
	for (const [entryPath, current] of remapped.entries()) entries.set(entryPath, current);
}

function workspaceFileChangeTargetPath(change: WorkspaceDisplayFileChange, relativePath: string): string {
	if (change.operation === 'rename' && change.newName) {
		return joinWorkspaceFilePath(workspaceFileParentPath(relativePath), change.newName);
	}
	return joinWorkspaceFilePath(change.newParentPath ?? '', workspaceFileBasename(relativePath));
}

// Maps a displayed path back through staged renames and moves; null means a staged change created or replaced it.
export function workspaceFileServerPath(changes: WorkspaceDisplayFileChange[], relativePath: string): string | null {
	let current = normalizeWorkspaceRelativePath(relativePath);
	for (const change of changes.toReversed()) {
		const source = normalizeWorkspaceRelativePath(change.relativePath);
		const target =
			change.operation === 'rename' || change.operation === 'move' ? workspaceFileChangeTargetPath(change, source) : '';
		if (target && workspaceFilePathMatches(current, target)) current = remapWorkspaceFilePath(current, target, source);
		else if (workspaceFilePathMatches(current, source)) return null;
	}
	return current;
}

function workspaceFileDisplayPath(changes: WorkspaceDisplayFileChange[], relativePath: string): string | null {
	let current = relativePath;
	for (const change of changes) {
		if (change.operation === 'delete' && workspaceFilePathMatches(current, change.relativePath)) return null;
		if (change.operation !== 'rename' && change.operation !== 'move') continue;
		current = remapWorkspaceFilePath(
			current,
			change.relativePath,
			workspaceFileChangeTargetPath(change, change.relativePath)
		);
	}
	return current;
}

export function applyWorkspaceFileChangesForDisplay(
	files: WorkspaceDisplayEntry[],
	changes: WorkspaceDisplayFileChange[]
): WorkspaceDisplayEntry[] {
	const entries = new Map<string, WorkspaceDisplayEntry>(
		files.map((file) => {
			const modeType = file.mode?.[0];
			return [
				file.relativePath,
				{
					...file,
					name: file.name || workspaceFileBasename(file.relativePath),
					isDirectory: modeType ? modeType === 'd' : file.isDirectory,
					isSymlink: modeType ? modeType === 'l' : file.isSymlink
				}
			] as const;
		})
	);

	for (const change of changes) {
		const relativePath = normalizeWorkspaceRelativePath(change.relativePath);
		switch (change.operation) {
			case 'create_file':
			case 'create_folder':
				entries.set(relativePath, {
					path: relativePath,
					relativePath,
					name: workspaceFileBasename(relativePath),
					isDirectory: change.operation === 'create_folder',
					size: 0,
					pending: true
				});
				break;
			case 'restore_file':
			case 'update_file': {
				const entry = entries.get(relativePath);
				if (entry) entries.set(relativePath, { ...entry, pending: true });
				break;
			}
			case 'rename':
			case 'move': {
				if (!entries.has(relativePath)) break;
				remapWorkspaceDisplayEntries(entries, relativePath, workspaceFileChangeTargetPath(change, relativePath));
				break;
			}
			case 'delete':
				for (const entryPath of entries.keys()) {
					if (workspaceFilePathMatches(entryPath, relativePath)) entries.delete(entryPath);
				}
				break;
		}
	}

	return [...entries.values()].sort((a, b) => a.relativePath.localeCompare(b.relativePath));
}

export function createWorkspaceFormData(manifest: object, files: File[]): FormData {
	const form = new FormData();
	form.append('manifest', JSON.stringify(manifest));
	for (const file of files) form.append('files', file, file.name);
	return form;
}
