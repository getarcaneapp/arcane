import type { User, VersionInfo } from '../api';

/** Who is signed in; `user` is null when nobody is. */
export type Session = {
	user: User | null;
	version: VersionInfo;
};
