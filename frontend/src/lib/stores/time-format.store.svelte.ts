import type { User } from '#lib/types/api.js';

let currentTimeFormat = $state<NonNullable<User['timeFormat']>>('auto');

export const timeFormatStore = {
	get current(): NonNullable<User['timeFormat']> {
		return currentTimeFormat;
	},
	set(value: NonNullable<User['timeFormat']>) {
		currentTimeFormat = value;
	},
	reset() {
		currentTimeFormat = 'auto';
	}
};
