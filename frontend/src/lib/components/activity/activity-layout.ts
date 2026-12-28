import type { UserPreferences } from '@getarcaneapp/types';

import { m } from '#lib/paraglide/messages.js';
import { userPreferenceState } from '#lib/utils/user-preferences.js';

export const activityCenterLayout = userPreferenceState('activityCenterLayout', 'tray');

export const activityCenterLayouts: {
	value: NonNullable<UserPreferences['activityCenterLayout']>;
	label: () => string;
}[] = [
	{ value: 'tray', label: m.activity_layout_tray },
	{ value: 'inspector', label: m.activity_layout_inspector }
];

export function isActivityCenterLayout(value: string): value is NonNullable<UserPreferences['activityCenterLayout']> {
	return activityCenterLayouts.some((layout) => layout.value === value);
}
