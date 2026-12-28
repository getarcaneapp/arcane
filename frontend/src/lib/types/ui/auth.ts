import type { User, VersionInfo } from '@getarcaneapp/types';

/** Who is signed in; `user` is null when nobody is. */
export type Session = {
	user: User | null;
	version: VersionInfo;
};
