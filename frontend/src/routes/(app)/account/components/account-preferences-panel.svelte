<script lang="ts">
	import type { UserPreferences } from '@getarcaneapp/types';
	import { getLayoutMode, layoutModeStore, type LayoutMode } from '@getarcaneapp/ui/hooks/layout-mode';
	import { Input } from '@getarcaneapp/ui/input';
	import { Switch } from '@getarcaneapp/ui/switch';
	import { mode } from 'mode-watcher';

	import AccentColorPicker from '#lib/components/accent-color/accent-color-picker.svelte';
	import ApplicationThemePicker from '#lib/components/application-theme/application-theme-picker.svelte';
	import FontFamilyPicker from '#lib/components/font-family-picker.svelte';
	import FontSizePicker from '#lib/components/font-size-picker.svelte';
	import SelectWithLabel from '#lib/components/form/select-with-label.svelte';
	import LocalePicker from '#lib/components/locale-picker.svelte';
	import SettingsPanels from '#lib/components/settings/settings-panels.svelte';
	import SettingsRow from '#lib/components/settings/settings-row.svelte';
	import SettingsSection from '#lib/components/settings/settings-section.svelte';
	import ThemeModeSelector from '#lib/components/theme-mode/theme-mode-selector.svelte';
	import TimeFormatPicker from '#lib/components/time-format-picker.svelte';
	import { DEFAULT_LANDING_PAGE, getLandingPageNavItems } from '#lib/config/navigation-config.js';
	import { m } from '#lib/paraglide/messages.js';
	import userStore from '#lib/stores/user-store.svelte.js';
	import {
		applyAccentColor,
		applyGlassEffects,
		applyInterfaceAnimations,
		applyOledMode
	} from '#lib/utils/theme.svelte.js';
	import { saveUserPreferences } from '#lib/utils/user-preferences.js';

	import AccountBackdropSettings from './account-backdrop-settings.svelte';
	import AllEnvironmentsPreferences from './all-environments-preferences.svelte';

	const currentUser = $derived(userStore.current);
	const preferences = $derived(currentUser?.preferences ?? {});
	const applicationThemeValue = $derived<string>(preferences.applicationTheme ?? 'default');
	const accentColorValue = $derived(
		preferences.accentColor && preferences.accentColor !== 'default' ? preferences.accentColor : 'theme'
	);
	const iconCatalogValue = $derived(preferences.iconCatalog ?? 'selfhst');
	const oledModeEnabled = $derived(preferences.oledMode ?? false);
	const glassEffectsEnabled = $derived(preferences.glassEffectsEnabled ?? true);
	const animationsEnabled = $derived(preferences.animationsEnabled ?? true);
	const keyboardShortcutsEnabled = $derived(preferences.keyboardShortcutsEnabled ?? true);
	const mobileNavigationShowLabels = $derived(preferences.mobileNavigationShowLabels ?? true);
	const projectEditorLayoutValue = $derived<NonNullable<UserPreferences['defaultProjectEditorLayout']>>(
		preferences.defaultProjectEditorLayout === 'classic' ? 'classic' : 'tree'
	);
	const isDarkMode = $derived(mode.current === 'dark');
	const isDefaultApplicationTheme = $derived(applicationThemeValue === 'default');

	const iconCatalogOptions = $derived([
		{ value: 'selfhst', label: m.icon_catalog_selfhst(), description: m.icon_catalog_selfhst_description() },
		{
			value: 'dashboard-icons',
			label: m.icon_catalog_dashboard_icons(),
			description: m.icon_catalog_dashboard_icons_description()
		}
	]);
	const editorTabWidthOptions = $derived(
		[2, 4, 8].map((count) => ({ value: String(count), label: m.spaces_count({ count }) }))
	);
	const projectEditorLayoutOptions = $derived([
		{ value: 'classic', label: m.classic(), description: m.project_editor_layout_classic_description() },
		{ value: 'tree', label: m.tree(), description: m.project_editor_layout_tree_description() }
	]);
	// Device-local (localStorage), not part of the account preferences: a user may want
	// desktop layout on a tablet and automatic on a phone.
	const layoutModeValue = $derived<LayoutMode>(getLayoutMode());
	const layoutModeOptions = $derived([
		{ value: 'auto', label: m.automatic(), description: m.layout_mode_auto_description() },
		{ value: 'mobile', label: m.layout_mode_mobile(), description: m.layout_mode_mobile_description() },
		{ value: 'desktop', label: m.layout_mode_desktop(), description: m.layout_mode_desktop_description() }
	]);
	const toastPositionValue = $derived<NonNullable<UserPreferences['toastPosition']>>(
		preferences.toastPosition ?? 'auto'
	);
	const toastPositionOptions = $derived([
		{ value: 'auto', label: m.automatic(), description: m.toast_position_auto_description() },
		{ value: 'top-left', label: m.toast_position_top_left() },
		{ value: 'top-center', label: m.toast_position_top_center() },
		{ value: 'top-right', label: m.toast_position_top_right() },
		{ value: 'bottom-left', label: m.toast_position_bottom_left() },
		{ value: 'bottom-center', label: m.toast_position_bottom_center() },
		{ value: 'bottom-right', label: m.toast_position_bottom_right() }
	]);
	const rowActionsStyleOptions = $derived([
		{ value: 'floating', label: m.row_actions_style_floating() },
		{ value: 'compact', label: m.row_actions_style_compact() },
		{ value: 'plain', label: m.row_actions_style_plain() },
		{ value: 'edge', label: m.row_actions_style_edge() }
	]);
	const presetShells = ['auto', '/bin/sh', '/bin/bash', '/bin/ash', '/bin/zsh'];
	const defaultShellOptions = $derived([
		{ value: 'environment', label: m.environment_default() },
		{ value: 'auto', label: m.auto(), description: m.auto_shell_description() },
		...presetShells.slice(1).map((shell) => ({ value: shell, label: shell })),
		{ value: 'custom', label: m.custom(), description: m.docker_shell_custom_description() }
	]);
	let customDefaultShell = $state(false);
	const defaultShellValue = $derived.by(() => {
		const current = preferences.defaultShell ?? '';
		if (customDefaultShell) return 'custom';
		if (current === '') return 'environment';
		if (presetShells.includes(current)) return current;
		return 'custom';
	});

	function handleDefaultShellChange(value: string) {
		customDefaultShell = value === 'custom';
		if (customDefaultShell) return;
		void saveUserPreferences({ defaultShell: value === 'environment' ? '' : value });
	}

	function handleCustomDefaultShellChange(value: string) {
		const shell = value.trim();
		if (!shell) return;
		customDefaultShell = false;
		void saveUserPreferences({ defaultShell: shell });
	}

	const landingPageOptions = $derived(getLandingPageNavItems().map((item) => ({ value: item.url, label: item.title })));
	const landingValue = $derived.by(() => {
		const current = preferences.defaultLandingPage ?? DEFAULT_LANDING_PAGE;
		return landingPageOptions.some((option) => option.value === current) ? current : DEFAULT_LANDING_PAGE;
	});
</script>

{#snippet themePanel()}
	<SettingsSection title={m.theme()}>
		<SettingsRow label={m.account_theme()} description={m.appearance_theme_current_user_description()} layout="switch">
			{#snippet children({ describedBy })}
				<ThemeModeSelector aria-describedby={describedBy} />
			{/snippet}
		</SettingsRow>
		<SettingsRow label={m.application_theme()} description={m.application_theme_description()} layout="wide">
			{#snippet children({ describedBy })}
				<ApplicationThemePicker
					selectedTheme={applicationThemeValue}
					accentColor={accentColorValue}
					onSelect={(value) => void saveUserPreferences({ applicationTheme: value })}
					aria-describedby={describedBy}
				/>
			{/snippet}
		</SettingsRow>
		<SettingsRow label={m.accent_color()} info={m.accent_color_description()} layout="wide">
			{#snippet children({ describedBy })}
				<AccentColorPicker
					previousColor={accentColorValue}
					selectedColor={accentColorValue}
					onSelect={(value) => {
						applyAccentColor(value);
						void saveUserPreferences({ accentColor: value });
					}}
					aria-describedby={describedBy}
				/>
			{/snippet}
		</SettingsRow>
		<SettingsRow label={m.oled_mode()} info={m.oled_mode_description()} layout="switch">
			{#snippet children({ describedBy })}
				<Switch
					id="account-oled-mode"
					checked={oledModeEnabled}
					disabled={!isDefaultApplicationTheme}
					onCheckedChange={(checked) => {
						applyOledMode(checked);
						void saveUserPreferences({ oledMode: checked });
					}}
					aria-describedby={describedBy}
				/>
			{/snippet}
			{#snippet helpText()}
				{#if !isDefaultApplicationTheme}
					<span class="italic">{m.oled_mode_requires_default_theme()}</span>
				{:else if !isDarkMode}
					<span class="italic">{m.oled_mode_requires_dark()}</span>
				{/if}
			{/snippet}
		</SettingsRow>
		<SettingsRow label={m.icon_catalog()} info={m.icon_catalog_description()} layout="switch">
			{#snippet children({ describedBy })}
				<div class="w-52">
					<SelectWithLabel
						id="account-icon-catalog"
						label={m.icon_catalog()}
						hideLabel
						triggerSize="sm"
						value={iconCatalogValue}
						options={iconCatalogOptions}
						onValueChange={(value) =>
							void saveUserPreferences({ iconCatalog: value as NonNullable<UserPreferences['iconCatalog']> })
						}
						aria-describedby={describedBy}
					/>
				</div>
			{/snippet}
		</SettingsRow>
	</SettingsSection>
{/snippet}
{#snippet effectsPanel()}
	<SettingsSection title={m.background_and_effects()}>
		<AccountBackdropSettings />
		<SettingsRow label={m.glass_effects()} info={m.glass_effects_description()} layout="switch">
			{#snippet children({ describedBy })}
				<Switch
					id="account-glass-effects"
					checked={glassEffectsEnabled}
					onCheckedChange={(checked) => {
						applyGlassEffects(checked);
						void saveUserPreferences({ glassEffectsEnabled: checked });
					}}
					aria-describedby={describedBy}
				/>
			{/snippet}
		</SettingsRow>
		<SettingsRow label={m.interface_animations()} info={m.interface_animations_description()} layout="switch">
			{#snippet children({ describedBy })}
				<Switch
					id="account-animations"
					checked={animationsEnabled}
					onCheckedChange={(checked) => {
						applyInterfaceAnimations(checked);
						void saveUserPreferences({ animationsEnabled: checked });
					}}
					aria-describedby={describedBy}
				/>
			{/snippet}
		</SettingsRow>
	</SettingsSection>
{/snippet}
{#snippet typographyPanel()}
	<SettingsSection title={m.text_and_fonts()}>
		<div class="space-y-2 bg-muted/30 px-5 py-4">
			<p class="text-xs font-semibold text-muted-foreground">{m.preview()}</p>
			<p>{m.font_preview_sample()}</p>
			<p class="font-mono">{m.font_preview_sample()}</p>
			<p class="font-code">{m.font_preview_sample()}</p>
		</div>
		<SettingsRow label={m.font_size()} info={m.font_size_description()} layout="switch">
			{#snippet children({ describedBy })}
				<FontSizePicker aria-describedby={describedBy} />
			{/snippet}
		</SettingsRow>
		<SettingsRow label={m.interface_font()} info={m.interface_font_description()} layout="switch">
			{#snippet children({ describedBy })}
				<FontFamilyPicker kind="interface" aria-describedby={describedBy} />
			{/snippet}
		</SettingsRow>
		<SettingsRow label={m.monospace_font()} info={m.monospace_font_description()} layout="switch">
			{#snippet children({ describedBy })}
				<FontFamilyPicker kind="monospace" aria-describedby={describedBy} />
			{/snippet}
		</SettingsRow>
		<SettingsRow label={m.code_font()} info={m.code_font_description()} layout="switch">
			{#snippet children({ describedBy })}
				<FontFamilyPicker kind="code" aria-describedby={describedBy} />
			{/snippet}
		</SettingsRow>
	</SettingsSection>
{/snippet}
{#snippet navigationPanel()}
	<SettingsSection title={m.layout_and_navigation()}>
		<SettingsRow label={m.layout_mode()} info={m.layout_mode_description()} layout="switch">
			{#snippet children({ describedBy })}
				<div class="w-52">
					<SelectWithLabel
						id="account-layout-mode"
						label={m.layout_mode()}
						hideLabel
						triggerSize="sm"
						value={layoutModeValue}
						options={layoutModeOptions}
						onValueChange={(value) => (layoutModeStore.current = value as LayoutMode)}
						aria-describedby={describedBy}
					/>
				</div>
			{/snippet}
		</SettingsRow>
		<SettingsRow
			label={m.navigation_default_landing_page_label()}
			info={m.navigation_default_landing_page_description()}
			layout="switch"
		>
			{#snippet children({ describedBy })}
				<div class="w-52">
					<SelectWithLabel
						id="account-default-landing-page"
						label={m.navigation_default_landing_page_label()}
						hideLabel
						triggerSize="sm"
						value={landingValue}
						options={landingPageOptions}
						onValueChange={(value) => void saveUserPreferences({ defaultLandingPage: value })}
						aria-describedby={describedBy}
					/>
				</div>
			{/snippet}
		</SettingsRow>
		<SettingsRow
			label={m.navigation_keyboard_shortcuts_label()}
			info={m.navigation_keyboard_shortcuts_description()}
			layout="switch"
		>
			{#snippet children({ describedBy })}
				<Switch
					id="account-keyboard-shortcuts"
					checked={keyboardShortcutsEnabled}
					onCheckedChange={(checked) => void saveUserPreferences({ keyboardShortcutsEnabled: checked })}
					aria-describedby={describedBy}
				/>
			{/snippet}
		</SettingsRow>
		<SettingsRow label={m.toast_position()} info={m.toast_position_description()} layout="switch">
			{#snippet children({ describedBy })}
				<div class="w-52">
					<SelectWithLabel
						id="account-toast-position"
						label={m.toast_position()}
						hideLabel
						triggerSize="sm"
						value={toastPositionValue}
						options={toastPositionOptions}
						onValueChange={(value) =>
							void saveUserPreferences({ toastPosition: value as NonNullable<UserPreferences['toastPosition']> })
						}
						aria-describedby={describedBy}
					/>
				</div>
			{/snippet}
		</SettingsRow>
		<SettingsRow label={m.row_actions_style()} info={m.row_actions_style_description()} layout="switch">
			{#snippet children({ describedBy })}
				<div class="w-52">
					<SelectWithLabel
						id="account-row-actions-style"
						label={m.row_actions_style()}
						hideLabel
						triggerSize="sm"
						value={preferences.rowActionsStyle ?? 'floating'}
						options={rowActionsStyleOptions}
						onValueChange={(value) =>
							void saveUserPreferences({ rowActionsStyle: value as NonNullable<UserPreferences['rowActionsStyle']> })
						}
						aria-describedby={describedBy}
					/>
				</div>
			{/snippet}
		</SettingsRow>
		<SettingsRow label={m.navigation_show_labels_label()} info={m.navigation_show_labels_description()} layout="switch">
			{#snippet children({ describedBy })}
				<Switch
					id="account-mobile-nav-labels"
					checked={mobileNavigationShowLabels}
					onCheckedChange={(checked) => void saveUserPreferences({ mobileNavigationShowLabels: checked })}
					aria-describedby={describedBy}
				/>
			{/snippet}
		</SettingsRow>
	</SettingsSection>
{/snippet}
{#snippet regionPanel()}
	<SettingsSection title={m.language_and_region()}>
		<SettingsRow label={m.language()} info={m.account_language_desc()} layout="switch">
			{#snippet children({ describedBy })}
				<LocalePicker inline id="accountLocalePicker" aria-describedby={describedBy} />
			{/snippet}
		</SettingsRow>
		<SettingsRow label={m.time_format()} info={m.account_time_format_desc()} layout="switch">
			{#snippet children({ describedBy })}
				<TimeFormatPicker id="accountTimeFormatPicker" aria-describedby={describedBy} />
			{/snippet}
		</SettingsRow>
	</SettingsSection>
{/snippet}
{#snippet editorPanel()}
	<SettingsSection title={m.editor()}>
		<SettingsRow label={m.project_editor_layout()} info={m.project_editor_layout_description()} layout="switch">
			{#snippet children({ describedBy })}
				<div class="w-52">
					<SelectWithLabel
						id="account-project-editor-layout"
						label={m.project_editor_layout()}
						hideLabel
						triggerSize="sm"
						value={projectEditorLayoutValue}
						options={projectEditorLayoutOptions}
						onValueChange={(value) =>
							void saveUserPreferences({
								defaultProjectEditorLayout: value as NonNullable<UserPreferences['defaultProjectEditorLayout']>
							})
						}
						aria-describedby={describedBy}
					/>
				</div>
			{/snippet}
		</SettingsRow>
		<SettingsRow label={m.editor_tab_width()} info={m.editor_tab_width_description()} layout="switch">
			{#snippet children({ describedBy })}
				<div class="w-52">
					<SelectWithLabel
						id="account-editor-tab-width"
						label={m.editor_tab_width()}
						hideLabel
						triggerSize="sm"
						value={String(preferences.editorTabWidth ?? 2)}
						options={editorTabWidthOptions}
						onValueChange={(value) =>
							void saveUserPreferences({
								editorTabWidth: Number(value) as NonNullable<UserPreferences['editorTabWidth']>
							})
						}
						aria-describedby={describedBy}
					/>
				</div>
			{/snippet}
		</SettingsRow>
	</SettingsSection>
{/snippet}
{#snippet containersPanel()}
	<SettingsSection title={m.containers()}>
		<SettingsRow label={m.docker_default_shell_label()} info={m.default_shell_preference_description()} layout="switch">
			{#snippet children({ describedBy })}
				<div class="w-52">
					<SelectWithLabel
						id="account-default-shell"
						label={m.docker_default_shell_label()}
						hideLabel
						triggerSize="sm"
						value={defaultShellValue}
						options={defaultShellOptions}
						onValueChange={handleDefaultShellChange}
						aria-describedby={describedBy}
					/>
					{#if defaultShellValue === 'custom'}
						<Input
							class="mt-2"
							value={presetShells.includes(preferences.defaultShell ?? '') ? '' : preferences.defaultShell}
							placeholder={m.shell_custom_placeholder()}
							aria-label={m.custom()}
							aria-describedby={describedBy}
							onchange={(e) => handleCustomDefaultShellChange(e.currentTarget.value)}
						/>
					{/if}
				</div>
			{/snippet}
		</SettingsRow>
	</SettingsSection>
{/snippet}
{#snippet agentsPanel()}
	<AllEnvironmentsPreferences />
{/snippet}
<SettingsPanels
	panels={[
		{ title: m.theme(), content: themePanel },
		{ title: m.background_and_effects(), content: effectsPanel },
		{ title: m.text_and_fonts(), content: typographyPanel },
		{ title: m.layout_and_navigation(), content: navigationPanel },
		{ title: m.language_and_region(), content: regionPanel },
		{ title: m.editor(), content: editorPanel },
		{ title: m.containers(), content: containersPanel },
		{ title: m.environments_title(), content: agentsPanel }
	]}
/>
