import type { SettingState, Settings, SettingsRuntime } from '../api';

export type MixedSettingValue = {
	label: string;
	environments: string[];
	apply: () => void;
};

export interface ResolvedSettings {
	values: Partial<Settings>;
	meta: Partial<Record<keyof Settings, SettingState>>;
	runtime: SettingsRuntime;
	readOnly: boolean;
}
