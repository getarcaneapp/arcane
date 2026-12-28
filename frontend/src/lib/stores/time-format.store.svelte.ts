import type { User } from '@getarcaneapp/types';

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
