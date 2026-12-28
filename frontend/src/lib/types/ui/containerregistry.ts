import type { ContainerRegistryRepository, ContainerRegistryRepositoryTag } from '../api';

export type ContainerRegistryRepositoryRow = ContainerRegistryRepository & { id: string };

export type ContainerRegistryRepositoryTagRow = ContainerRegistryRepositoryTag & { id: string };
