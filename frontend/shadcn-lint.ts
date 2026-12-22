import type { UserConfig } from 'vite-plus';

type Rules = NonNullable<UserConfig['lint']>['rules'];

export const shadcnRules: Rules = {
	'shadcn/no-restyle': ['error', { allow: ['layout'] }],
	'shadcn/no-raw-colors': 'error',
	'shadcn/no-arbitrary-values': 'error',
	'shadcn/no-inline-styles': 'error',
	'shadcn/no-unknown-classes': 'error',
	'shadcn/require-static-classes': 'error'
};

// UI components own their styles.
export const uiRules: Rules = {
	'shadcn/no-restyle': 'off',
	'shadcn/no-arbitrary-values': 'off',
	'shadcn/require-static-classes': 'off'
};
