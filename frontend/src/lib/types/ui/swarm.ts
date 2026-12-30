import type { SwarmConfig, SwarmSecret } from '@getarcaneapp/types';

export const SWARM_STATUS_DEPENDENCY = 'app:swarm-status';

export type SwarmKvKind = 'secrets' | 'configs';

export type SwarmKvSummary = SwarmConfig | SwarmSecret;
