import { m } from '#lib/paraglide/messages.js';
import type { ActivityCenterLayout } from '#lib/types/user.js';
import { userPreferenceState } from '#lib/utils/user-preferences.js';

export type { ActivityCenterLayout };

export const activityCenterLayout = userPreferenceState('activityCenterLayout', 'tray');

export const activityCenterLayouts: { value: ActivityCenterLayout; label: () => string }[] = [
	{ value: 'tray', label: m.activity_layout_tray },
	{ value: 'inspector', label: m.activity_layout_inspector }
];

export function isActivityCenterLayout(value: string): value is ActivityCenterLayout {
	return activityCenterLayouts.some((layout) => layout.value === value);
}
