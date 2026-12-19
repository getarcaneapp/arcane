import * as m from '#lib/paraglide/messages.js';

import FileDropZone from './file-drop-zone.svelte';
import { type FileRejectedReason, type FileDropZoneProps } from './types';
export { MEGABYTE, displaySize } from './display-size';

/** The rejection reason in the user's language. */
export function fileRejectedMessage(reason: FileRejectedReason): string {
	switch (reason) {
		case 'Maximum file size exceeded':
			return m.file_too_large();
		case 'File type not allowed':
			return m.unsupported_file_type();
		case 'Maximum files uploaded':
			return m.too_many_files();
	}
}

export { FileDropZone, type FileDropZoneProps };
