<script lang="ts">
	import type { ResolvedPathname } from '$app/types';
	import type { Category, PermissionsManifest, User } from '@getarcaneapp/types';
	import { useQueryClient } from '@tanstack/svelte-query';
	import { onMount } from 'svelte';

	import CategoryIndexPage from '#lib/components/category-index-page.svelte';
	import type { CategoryGroup, NormalizedCategory } from '#lib/components/category-index-page.types.js';
	import { filterByPermissions, getNavigationItems } from '#lib/config/navigation-config.js';
	import { useCategorySearch } from '#lib/hooks/use-category-search.svelte.js';
	import {
		SettingsIcon,
		UserIcon,
		SecurityIcon,
		LockIcon,
		NotificationsIcon,
		DockerBrandIcon,
		ApiKeyIcon,
		JobsIcon,
		CodeIcon,
		GlobeIcon,
		ActivityIcon,
		StatsIcon,
		AgentIcon,
		BackupIcon,
		VolumesIcon,
		ClockIcon,
		ConnectionIcon,
		PaletteIcon,
		type IconType
	} from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { settingsCategoriesQuery } from '#lib/query/settings.js';
	import { settingsSearchService } from '#lib/services/settings-search.js';
	import { handleApiResultWithCallbacks } from '#lib/utils/api.js';
	import { canReachAccessSurfaceUrl } from '#lib/utils/auth.js';
	import { normalizeCategory } from '#lib/utils/category-page.js';
	import { tryCatch } from '#lib/utils/try-catch.js';

	interface IndexGroup {
		id: string;
		title: string;
		urls: string[];
	}

	interface Props {
		rootUrl: ResolvedPathname;
		title: string;
		subtitle?: string;
		searchPlaceholder: string;
		groups: IndexGroup[];
		extraCategories?: NormalizedCategory[];
		navOnlyDescriptions?: Record<string, () => string>;
		user: User | null | undefined;
		permissionsManifest: PermissionsManifest | null | undefined;
	}

	let {
		rootUrl,
		title,
		subtitle,
		searchPlaceholder,
		groups,
		extraCategories = [],
		navOnlyDescriptions = {},
		user,
		permissionsManifest
	}: Props = $props();

	const queryClient = useQueryClient();
	let settingsCategories = $state.raw<Category[]>([]);
	const categorySearch = useCategorySearch<Category>({
		search: (query) => settingsSearchService.search(query),
		filter: isAccessibleCategory
	});

	const iconMap: Record<string, IconType> = {
		settings: SettingsIcon,
		database: DockerBrandIcon,
		lock: LockIcon,
		shield: SecurityIcon,
		bell: NotificationsIcon,
		user: UserIcon,
		apikey: ApiKeyIcon,
		jobs: JobsIcon,
		code: CodeIcon,
		globe: GlobeIcon,
		activity: ActivityIcon,
		metrics: StatsIcon,
		remoteenvironment: AgentIcon,
		backup: BackupIcon,
		volumes: VolumesIcon,
		clock: ClockIcon,
		connection: ConnectionIcon,
		palette: PaletteIcon
	};

	const categoryMessages: Record<string, { title: () => string; description: () => string }> = {
		storage: {
			title: m.storage_limits,
			description: m.settings_category_storage_description
		},
		docker: {
			title: m.docker_title,
			description: m.settings_category_docker_description
		},
		timeouts: {
			title: m.timeouts_settings,
			description: m.timeouts_settings_description
		},
		tunnel: {
			title: m.agent_tunnel_settings,
			description: m.agent_tunnel_settings_description
		},
		build: {
			title: m.builds,
			description: m.build_settings_page_description
		},
		activity: {
			title: m.activity,
			description: m.activity_settings_description
		},
		metrics: {
			title: m.containers_nav_metrics,
			description: m.metrics_settings_description
		},
		authentication: {
			title: m.authentication,
			description: m.authentication_description
		},
		notifications: {
			title: m.notifications_title,
			description: m.settings_category_notifications_description
		},
		users: {
			title: m.users_title,
			description: m.users_subtitle
		},
		apikeys: {
			title: m.api_key_page_title,
			description: m.settings_category_api_keys_description
		},
		webhooks: {
			title: m.webhook_page_title,
			description: m.webhook_page_description
		},
		jobschedule: {
			title: m.automations,
			description: m.settings_category_automations_description
		},
		security: {
			title: m.security,
			description: m.settings_category_security_description
		},
		remotedestinations: {
			title: m.remote_destinations_title,
			description: m.remote_destinations_description
		},
		systembackups: {
			title: m.system_backups_title,
			description: m.system_backups_description
		},
		branding: {
			title: m.branding,
			description: m.branding_description
		},
		connectivity: {
			title: m.connectivity,
			description: m.connectivity_description
		}
	};

	onMount(async () => {
		await handleApiResultWithCallbacks({
			result: await tryCatch(queryClient.fetchQuery(settingsCategoriesQuery())),
			message: m.common_load_failed({ resource: title }),
			onSuccess: (categories) => {
				settingsCategories = categories;
			}
		});
	});

	function isAccessibleCategory(category: Category) {
		if (!category.url.startsWith(`${rootUrl}/`)) return false;
		if (!permissionsManifest?.accessSurfaces?.length) return true;
		return canReachAccessSurfaceUrl(permissionsManifest, category.url, user);
	}

	function normalize(category: Category): NormalizedCategory {
		return {
			...normalizeCategory(category, categoryMessages[category.id], iconMap, SettingsIcon),
			matchingItems: category.matchingSettings
		};
	}

	const navOnlyCategories = $derived(
		filterByPermissions(
			getNavigationItems().adminItems.find((item) => item.url === rootUrl)?.items,
			user ?? null,
			permissionsManifest
		).flatMap((item): NormalizedCategory[] => {
			const description = navOnlyDescriptions[item.url];
			if (!description) return [];
			return [
				{
					id: item.url,
					title: item.title,
					description: description(),
					icon: item.icon,
					href: item.url
				}
			];
		})
	);

	const groupedCategories = $derived.by((): CategoryGroup[] => {
		const categories = [
			...settingsCategories.filter(isAccessibleCategory).map(normalize),
			...navOnlyCategories,
			...extraCategories
		];
		return groups
			.map((group) => ({
				id: group.id,
				title: group.title,
				categories: group.urls.flatMap((url) => categories.filter((category) => category.href === url))
			}))
			.filter((group) => group.categories.length > 0);
	});

	const searchResults = $derived.by((): NormalizedCategory[] => {
		const query = categorySearch.searchQuery.trim().toLowerCase();
		return [
			...categorySearch.searchResults.map(normalize),
			...[...navOnlyCategories, ...extraCategories].filter(({ title, description }) =>
				`${title}\n${description}`.toLowerCase().includes(query)
			)
		];
	});

	const searchAdapter = {
		get searchQuery() {
			return categorySearch.searchQuery;
		},
		set searchQuery(value: string) {
			categorySearch.searchQuery = value;
		},
		get showSearchResults() {
			return categorySearch.showSearchResults;
		},
		get searchResults() {
			return searchResults;
		},
		get isSearching() {
			return categorySearch.isSearching;
		},
		get searchError() {
			return categorySearch.searchError;
		},
		performSearch: categorySearch.performSearch,
		debouncedSearch: categorySearch.debouncedSearch,
		clearSearch: categorySearch.clearSearch
	};
</script>

<CategoryIndexPage
	{title}
	{subtitle}
	{searchPlaceholder}
	clearSearchLabel={m.common_clear_search()}
	searchingLabel={m.searching()}
	searchFailedLabel={m.common_search_failed()}
	noResultsTitle={m.settings_no_results()}
	noResultsDescription={m.settings_no_results_description()}
	matchingItemsLabel={m.settings_matching_settings()}
	goToPageLabel={m.settings_go_to_page()}
	groups={groupedCategories}
	categorySearch={searchAdapter}
>
	{#snippet resultsHeading()}
		{searchResults.length === 1
			? m.settings_search_results_one({
					query: categorySearch.searchQuery
				})
			: m.settings_search_results({
					query: categorySearch.searchQuery,
					count: searchResults.length
				})}
	{/snippet}
	{#snippet moreKeywords(count: number)}
		{m.count_more({ count })}
	{/snippet}
</CategoryIndexPage>
