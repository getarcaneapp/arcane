import type { EnvironmentRef, PluginInfo } from '../api';

export type PluginEnvironment = EnvironmentRef & { form: PluginInfo['form'] };
