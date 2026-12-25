import type { AccessSurface, PermissionsManifest } from '#lib/types/role.js';
import { GLOBAL_SCOPE, SUDO_PERMISSION } from '#lib/types/role.js';
import type { User } from '#lib/types/user.js';

type SurfaceIndex = Map<string, AccessSurface>;

let cachedSurfaces: AccessSurface[] | undefined;
let cachedSurfaceIndex: SurfaceIndex | undefined;

export function canReachAccessSurface(
	manifest: PermissionsManifest | null | undefined,
	surfaceId: string | undefined,
	user: User | null | undefined,
	envId?: string
): boolean {
	if (!surfaceId || !user) return false;
	const surfaces = manifest?.accessSurfaces;
	if (!surfaces?.length) return false;

	return canReachSurface(getSurfaceIndex(surfaces), surfaceId, user, envId, new Set());
}

export function getRouteAccessSurfaces(manifest: PermissionsManifest | null | undefined): AccessSurface[] {
	return (manifest?.accessSurfaces ?? [])
		.filter((surface) => !!surface.url)
		.slice()
		.sort((a, b) => {
			const aTemplates = (a.url ?? '').split('{').length - 1;
			const bTemplates = (b.url ?? '').split('{').length - 1;
			if (aTemplates !== bTemplates) return aTemplates - bTemplates;
			return (b.url?.length ?? 0) - (a.url?.length ?? 0);
		});
}

export function getFallbackAccessSurfaces(manifest: PermissionsManifest | null | undefined): AccessSurface[] {
	return (manifest?.accessSurfaces ?? [])
		.filter((surface) => !!surface.url && !!surface.fallbackOrder)
		.slice()
		.sort((a, b) => (a.fallbackOrder ?? 0) - (b.fallbackOrder ?? 0));
}

export function pathMatchesAccessSurface(path: string, surface: AccessSurface): boolean {
	const template = surface.url;
	if (!template) return false;

	const pathSegments = splitPath(path);
	const templateSegments = splitPath(template);
	if (templateSegments.length !== pathSegments.length) return false;

	for (let i = 0; i < templateSegments.length; i++) {
		const expected = templateSegments[i];
		const actual = pathSegments[i];
		if (!expected || !actual) return false;
		if (isTemplateSegment(expected)) continue;
		if (expected !== actual) return false;
	}

	return true;
}

function canReachSurface(
	surfaces: SurfaceIndex,
	surfaceId: string,
	user: User,
	envId: string | undefined,
	visiting: Set<string>
): boolean {
	if (visiting.has(surfaceId)) return false;

	const surface = surfaces.get(surfaceId);
	if (!surface) return false;

	if (surface.accessMode === 'any-child') {
		visiting.add(surfaceId);
		const reachable = (surface.children ?? []).some((childId) =>
			canReachSurface(surfaces, childId, user, envId, visiting)
		);
		visiting.delete(surfaceId);
		return reachable;
	}

	const permissions = surface.permissions ?? [];
	if (permissions.length === 0) return false;

	if (surface.matchMode === 'all-of') {
		return permissions.every((permission) => hasPermissionForScope(user, permission, surface.scopeMode, envId));
	}

	return permissions.some((permission) => hasPermissionForScope(user, permission, surface.scopeMode, envId));
}

export function hasPermissionForScope(
	user: User,
	permission: string,
	scopeMode: AccessSurface['scopeMode'],
	envId?: string
): boolean {
	const global = permissionsForEnv(user);
	if (global.has(SUDO_PERMISSION)) return true;

	switch (scopeMode) {
		case 'global-only':
			return global.has(permission);
		case 'env-plus-global':
			return permissionsForEnv(user, envId).has(permission);
		case 'any-effective-scope':
			return (
				Object.values(user.permissionsByEnv ?? {}).some((permissions) => permissions.includes(permission)) ||
				(resourceTargetablePermissions.has(permission) &&
					Object.values(user.resourcePermissionsByEnv ?? {}).some((grants) =>
						grants.some((grant) => grant.permissions.includes(permission))
					))
			);
		default:
			return false;
	}
}

const resourceTargetablePermissions = new Set([
	'containers:autoupdate',
	'containers:delete',
	'containers:exec',
	'containers:kill',
	'containers:list',
	'containers:logs',
	'containers:pause',
	'containers:read',
	'containers:redeploy',
	'containers:restart',
	'containers:start',
	'containers:stop',
	'containers:update',
	'gitops:backup',
	'gitops:bidirectional',
	'gitops:delete',
	'gitops:lifecycle',
	'gitops:list',
	'gitops:read',
	'gitops:sync',
	'gitops:update',
	'images:commit',
	'images:delete',
	'images:list',
	'images:patch',
	'images:push',
	'images:read',
	'images:tag',
	'networks:connect',
	'networks:delete',
	'networks:disconnect',
	'networks:list',
	'networks:read',
	'projects:archive',
	'projects:backup',
	'projects:delete',
	'projects:deploy',
	'projects:down',
	'projects:export',
	'projects:jobs:run',
	'projects:list',
	'projects:logs',
	'projects:read',
	'projects:restart',
	'projects:restore',
	'projects:update',
	'volumes:backup',
	'volumes:delete',
	'volumes:list',
	'volumes:read',
	'volumes:rename',
	'volumes:upload'
]);

// Permission refreshes replace the user snapshot, even when the user ID stays the same.
const permissionsByUser = new WeakMap<User, Map<string, ReadonlySet<string>>>();

export function permissionsForEnv(user: User, envId?: string): ReadonlySet<string> {
	let byEnv = permissionsByUser.get(user);
	if (!byEnv) {
		byEnv = new Map();
		permissionsByUser.set(user, byEnv);
	}

	const scope = envId || GLOBAL_SCOPE;
	const cached = byEnv.get(scope);
	if (cached) return cached;

	const permissions = new Set(user.permissionsByEnv?.[GLOBAL_SCOPE]);
	if (scope !== GLOBAL_SCOPE) {
		for (const permission of user.permissionsByEnv?.[scope] ?? []) permissions.add(permission);
		for (const grant of user.resourcePermissionsByEnv?.[scope] ?? []) {
			for (const permission of grant.permissions) {
				if (resourceTargetablePermissions.has(permission)) permissions.add(permission);
			}
		}
	}
	byEnv.set(scope, permissions);
	return permissions;
}

function buildSurfaceIndex(surfaces: AccessSurface[]): SurfaceIndex {
	return new Map(surfaces.map((surface) => [surface.id, surface]));
}

function getSurfaceIndex(surfaces: AccessSurface[]): SurfaceIndex {
	if (cachedSurfaces === surfaces && cachedSurfaceIndex) {
		return cachedSurfaceIndex;
	}

	cachedSurfaces = surfaces;
	cachedSurfaceIndex = buildSurfaceIndex(surfaces);
	return cachedSurfaceIndex;
}

function splitPath(path: string): string[] {
	const withoutQuery = path.split('?')[0] ?? '';
	const withoutHash = withoutQuery.split('#')[0] ?? '';
	return withoutHash.split('/').filter(Boolean);
}

function isTemplateSegment(segment: string): boolean {
	return segment.startsWith(':') || (segment.startsWith('{') && segment.endsWith('}'));
}
