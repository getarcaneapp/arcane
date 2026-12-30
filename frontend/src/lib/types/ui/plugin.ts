import type { EnvironmentRef, PluginInfo } from '@getarcaneapp/types';

export type PluginEnvironment = EnvironmentRef & { form: PluginInfo['form'] };
