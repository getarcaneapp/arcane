import type { ContainerRegistryRepository, ContainerRegistryRepositoryTag } from '@getarcaneapp/types';

export type ContainerRegistryRepositoryRow = ContainerRegistryRepository & { id: string };

export type ContainerRegistryRepositoryTagRow = ContainerRegistryRepositoryTag & { id: string };
