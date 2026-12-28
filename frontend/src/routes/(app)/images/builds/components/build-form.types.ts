import type { FormInputs } from '#lib/types/ui/form.js';

import type { BuildFormValues } from '../build-request';

export type SelectOption = {
	label: string;
	value: string;
	description?: string;
};

export type BuildProviderOption = SelectOption & {
	value: BuildFormValues['provider'];
};

export type BuildFormInputs = FormInputs<BuildFormValues>;
