import { goto, refreshAll } from '$app/navigation';
import type { QueryClient } from '@tanstack/svelte-query';

import { activityStore } from '#lib/stores/activity.store.svelte.js';
import { environmentStatusStore } from '#lib/stores/environment-status.store.svelte.js';
import { featureStore } from '#lib/stores/features.store.svelte.js';
import userStore from '#lib/stores/user-store.svelte.js';
import { versionStore } from '#lib/stores/version.store.svelte.js';
import type { MFAChallenge, AuthenticationResponse, SessionBootstrap } from '#lib/types/auth.js';
import type { AuthLogin, AutoLoginConfig } from '#lib/types/auth.js';
import type { OidcStatusInfo } from '#lib/types/auth.js';
import type { User } from '#lib/types/user.js';
import { parseInstant } from '#lib/utils/formatting.js';
import { getEffectiveLandingPage } from '#lib/utils/navigation.js';
import { tryCatch } from '#lib/utils/try-catch.js';

import BaseAPIService, { APIError, SessionCancelledError, currentSessionSignal } from './api-service';

const LEGACY_REFRESH_TOKEN_KEY = 'arcane_refresh_token';
const TOKEN_EXPIRY_KEY = 'arcane_token_expiry';
const REFRESH_LOCK_NAME = 'arcane-token-refresh';
const REFRESH_BUFFER_MS = 5 * 60 * 1000;
const REFRESH_JITTER_MS = 5000;
const REFRESH_RACE_GRACE_MS = 3000;
const REFRESH_RACE_POLL_MS = 150;

export class MFARequiredError extends Error {
	constructor(public readonly challenge: MFAChallenge) {
		super('Multi-factor authentication is required');
		this.name = 'MFARequiredError';
	}
}

class AuthService extends BaseAPIService {
	private refreshTimer: ReturnType<typeof setTimeout> | null = null;
	private isRefreshing = false;
	private refreshGeneration = 0;
	private refreshSubscribers: Array<(token: string | null, error?: Error) => void> = [];
	private logoutRequest: Promise<boolean> | null = null;

	constructor() {
		super();
		BaseAPIService.setTokenRefreshHandler(() => this.refreshAccessToken());
		if (typeof window === 'undefined') return;
		try {
			sessionStorage.removeItem(LEGACY_REFRESH_TOKEN_KEY);
			sessionStorage.removeItem(TOKEN_EXPIRY_KEY);
		} catch (e) {
			console.error('Failed to remove legacy token data:', e);
		}
		window.addEventListener('storage', (event) => {
			if (event.key !== TOKEN_EXPIRY_KEY) return;
			if (event.newValue) {
				this.scheduleTokenRefresh(event.newValue);
			} else {
				this.clearRefreshTimer();
			}
		});
	}

	resumeTokenRefresh(): void {
		const storedExpiry = this.getStoredExpiry();
		if (storedExpiry) this.scheduleTokenRefresh(storedExpiry);
	}

	private storeTokenData(expiresAt: string): void {
		if (typeof window === 'undefined') return;
		try {
			localStorage.setItem(TOKEN_EXPIRY_KEY, expiresAt);
			this.scheduleTokenRefresh(expiresAt);
		} catch (e) {
			console.error('Failed to store token data:', e);
		}
	}

	private getStoredExpiry(): string | null {
		if (typeof window === 'undefined') return null;
		try {
			return localStorage.getItem(TOKEN_EXPIRY_KEY);
		} catch {
			return null;
		}
	}

	private clearRefreshTimer(): void {
		if (this.refreshTimer) {
			clearTimeout(this.refreshTimer);
			this.refreshTimer = null;
		}
	}

	private clearTokenData(): void {
		if (typeof window === 'undefined') return;
		try {
			localStorage.removeItem(TOKEN_EXPIRY_KEY);
			this.clearRefreshTimer();
		} catch (e) {
			console.error('Failed to clear token data:', e);
		}
	}

	private scheduleTokenRefresh(expiresAt: string): void {
		if (typeof window === 'undefined') return;

		this.clearRefreshTimer();

		const expiryTime = parseInstant(expiresAt);
		if (!expiryTime) return;
		const timeUntilExpiry = Temporal.Now.instant().until(expiryTime).total('milliseconds');
		if (timeUntilExpiry <= REFRESH_JITTER_MS * 2) return;
		const bufferedTime = timeUntilExpiry - REFRESH_BUFFER_MS - Math.random() * REFRESH_JITTER_MS;
		const refreshTime = bufferedTime > 0 ? bufferedTime : timeUntilExpiry / 2;

		this.refreshTimer = setTimeout(() => {
			void tryCatch(this.refreshAccessToken()).then((result) => {
				if (result.error !== null) {
					const err = result.error;

					console.error('Background token refresh failed:', err);
				} else {
					return result.data;
				}
			});
		}, refreshTime);
	}

	private refreshedElsewhere(expiryBefore: string | null): boolean {
		const current = this.getStoredExpiry();
		const currentInstant = current ? parseInstant(current) : null;
		if (!current || current === expiryBefore || !currentInstant) return false;
		const beforeInstant = expiryBefore ? parseInstant(expiryBefore) : null;
		if (beforeInstant && Temporal.Instant.compare(currentInstant, beforeInstant) <= 0) return false;
		return Temporal.Now.instant().until(currentInstant).total('milliseconds') > REFRESH_BUFFER_MS;
	}

	private async refreshedElsewhereSoon(expiryBefore: string | null): Promise<boolean> {
		const deadline = Date.now() + REFRESH_RACE_GRACE_MS;
		while (!this.refreshedElsewhere(expiryBefore)) {
			if (Date.now() >= deadline) return false;
			await new Promise((resolve) => setTimeout(resolve, REFRESH_RACE_POLL_MS));
		}
		return true;
	}

	private async requestTokenRefresh(expiryBefore: string | null, session: AbortSignal): Promise<string | null> {
		if (this.refreshedElsewhere(expiryBefore)) return null;

		const response = await this.handleResponse<{
			token?: string;
			expiresAt?: string;
		}>(this.api.post('/auth/refresh'));

		if (session.aborted) throw new SessionCancelledError();
		if (response.expiresAt) {
			this.storeTokenData(response.expiresAt);
		}
		return response.token || null;
	}

	async refreshAccessToken(): Promise<string | null> {
		if (this.isRefreshing) {
			return new Promise<string | null>((resolve, reject) => {
				this.refreshSubscribers.push((token: string | null, error?: Error) => {
					if (error) reject(error);
					else resolve(token);
				});
			});
		}

		this.isRefreshing = true;
		const generation = ++this.refreshGeneration;
		const session = currentSessionSignal();
		const expiryBefore = this.getStoredExpiry();

		const coordinated = typeof navigator !== 'undefined' && 'locks' in navigator;
		let refreshRequest: Promise<string | null>;
		if (coordinated) {
			refreshRequest = navigator.locks.request(REFRESH_LOCK_NAME, () =>
				this.requestTokenRefresh(expiryBefore, session)
			);
		} else {
			refreshRequest = this.requestTokenRefresh(expiryBefore, session);
		}
		const refreshResult = await tryCatch(refreshRequest);

		const subscribers = generation === this.refreshGeneration ? this.refreshSubscribers : [];
		if (generation === this.refreshGeneration) {
			this.refreshSubscribers = [];
			this.isRefreshing = false;
		}

		if (session.aborted) {
			const cancelled = new SessionCancelledError();
			subscribers.forEach((callback) => callback(null, cancelled));
			throw cancelled;
		}
		if (refreshResult.error === null) {
			subscribers.forEach((callback) => callback(refreshResult.data));
			return refreshResult.data;
		}

		const error = refreshResult.error;
		const rejected = error instanceof APIError && error.status === 401;
		if (
			rejected &&
			(coordinated ? this.refreshedElsewhere(expiryBefore) : await this.refreshedElsewhereSoon(expiryBefore))
		) {
			subscribers.forEach((callback) => callback(null));
			return null;
		}
		const err = error instanceof Error ? error : new Error('Token refresh failed');
		console.error('Token refresh failed:', err);
		if (rejected) {
			this.clearTokenData();
		}
		subscribers.forEach((callback) => callback(null, err));
		throw err;
	}

	async login(credentials: AuthLogin): Promise<User> {
		const data = await this.handleResponse<AuthenticationResponse>(this.api.post('/auth/login', credentials));
		if (data.status === 'mfa_required') {
			if (!data.mfa) {
				throw new Error('The server did not provide an MFA challenge');
			}
			throw new MFARequiredError(data.mfa);
		}

		const user = await this.completeAuthentication(data);
		await refreshAll();
		// oxvelte-disable-next-line svelte/no-navigation-without-resolve -- The landing page is already resolved.
		void goto(getEffectiveLandingPage());

		return user;
	}

	async completeAuthentication(data: AuthenticationResponse): Promise<User> {
		if (data.status !== 'authenticated' || !data.user) {
			throw new Error('Authentication did not complete');
		}

		BaseAPIService.beginSession();
		if (data.expiresAt) {
			this.storeTokenData(data.expiresAt);
		}

		await userStore.setUser(data.user);
		return data.user;
	}

	async getCurrentUser(): Promise<User | null> {
		const response = await tryCatch(this.api.get<{ user?: User; data?: User }>('/auth/me'));
		if (response.error !== null) {
			userStore.clearUser();
			return null;
		}
		const user = (response.data.data.user || response.data.data.data) as User;
		const stored = await tryCatch(userStore.setUser(user));
		if (stored.error !== null) {
			userStore.clearUser();
			return null;
		}
		return user;
	}

	async getAuthUrl(redirectUri: string): Promise<string> {
		const response = (await this.handleResponse(this.api.post('/oidc/url', { redirectUri }))) as {
			authUrl: string;
		};
		return response.authUrl;
	}

	async handleCallback(code: string, state: string): Promise<AuthenticationResponse> {
		return this.handleResponse<AuthenticationResponse>(this.api.post('/oidc/callback', { code, state }));
	}

	async getStatus(): Promise<OidcStatusInfo> {
		return this.handleResponse(this.api.get('/oidc/status'));
	}

	async getSessionBootstrap(): Promise<SessionBootstrap> {
		return this.handleResponse<SessionBootstrap>(this.api.get('/auth/bootstrap'));
	}

	async changePassword(currentPassword: string, newPassword: string): Promise<void> {
		await this.handleResponse(
			this.api.post('/auth/password', {
				currentPassword,
				newPassword
			})
		);
	}

	resetAuthenticatedState(queryClient: QueryClient, options?: { restartMountedStores?: boolean }): void {
		queryClient.clear();
		featureStore.clear();
		const restartActivityStore = activityStore.stop({ resetState: true });
		const restartEnvironmentStatusStore = environmentStatusStore.stop();
		const restartVersionStore = versionStore.stop();
		userStore.clearUser();

		if (options?.restartMountedStores) {
			if (restartActivityStore) activityStore.start();
			if (restartEnvironmentStatusStore) environmentStatusStore.start();
			if (restartVersionStore) versionStore.start();
		}
	}

	/** Ends the local session, then revokes the server session. Resolves false when revocation is unconfirmed. */
	logout(queryClient: QueryClient): Promise<boolean> {
		// Reuse the pending request only while it still belongs to the current session.
		if (this.logoutRequest && currentSessionSignal().aborted) return this.logoutRequest;

		BaseAPIService.endSession();
		this.clearTokenData();
		this.refreshSubscribers.forEach((callback) => callback(null, new SessionCancelledError()));
		this.refreshSubscribers = [];
		this.isRefreshing = false;
		this.refreshGeneration++;
		this.resetAuthenticatedState(queryClient);

		const request: Promise<boolean> = tryCatch(this.api.post('/auth/logout', undefined, { timeout: 10_000 })).then(
			(result) => {
				if (this.logoutRequest === request) this.logoutRequest = null;
				return result.error === null;
			}
		);
		this.logoutRequest = request;
		return request;
	}

	async getAutoLoginConfig(): Promise<AutoLoginConfig | null> {
		const result = await tryCatch(this.handleResponse<AutoLoginConfig>(this.api.get('/auth/autologin')));
		return result.data;
	}

	async attemptSignIn(provider: 'autologin' | 'plugins'): Promise<User | null> {
		const result = await tryCatch(this.handleResponse<AuthenticationResponse>(this.api.post(`/auth/${provider}`)));
		if (result.error !== null || result.data.status === 'mfa_required') return null;
		return this.completeAuthentication(result.data);
	}
}

export const authService = new AuthService();
