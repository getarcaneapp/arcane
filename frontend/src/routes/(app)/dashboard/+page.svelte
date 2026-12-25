<script lang="ts">
	import { m } from '#lib/paraglide/messages.js';
	import userStore from '#lib/stores/user-store.svelte.js';

	import AllEnvironmentsView from './components/all-environments-view.svelte';

	const currentUser = $derived(userStore.current);

	const greetingBase = $derived.by(() => {
		const hour = Temporal.Now.zonedDateTimeISO().hour;
		if (hour >= 5 && hour < 12) return m.dashboard_greeting_morning();
		if (hour >= 12 && hour < 18) return m.dashboard_greeting_afternoon();
		if (hour >= 18 && hour < 23) return m.dashboard_greeting_evening();
		return m.welcome_back();
	});
	const greetingUserName = $derived.by(() => currentUser?.displayName?.trim() || currentUser?.username?.trim() || '');
	const dashboardHeroGreeting = $derived.by(() => {
		if (!greetingUserName) {
			return m.dashboard_greeting_without_name({ greeting: greetingBase });
		}
		return m.dashboard_greeting_with_name({ greeting: greetingBase, name: greetingUserName });
	});
</script>

<div class="flex flex-col gap-4 pb-6">
	<AllEnvironmentsView heroGreeting={dashboardHeroGreeting} />
</div>
