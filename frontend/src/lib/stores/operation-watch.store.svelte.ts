/** One operation owns the watch dialog and its streamed output at a time. */
function createOperationWatchStore() {
	let session = $state.raw<symbol>();
	let title = $state('');
	let log = $state.raw<{ lines: string[] }>({ lines: [] });
	let error = $state('');
	let onClose: (() => void) | undefined;
	let requestClose: ((confirm: () => void) => void) | undefined;

	function dismiss() {
		const hook = onClose;
		onClose = undefined;
		session = undefined;
		log = { lines: [] };
		error = '';
		hook?.();
	}

	return {
		get open() {
			return !!session;
		},
		set open(value: boolean) {
			if (value || !session) return;
			if (onClose && requestClose) {
				// Dismissing an attached session stops the project. Confirm only that session.
				const current = session;
				requestClose(() => {
					if (session === current) dismiss();
				});
				return;
			}
			dismiss();
		},
		get session() {
			return session;
		},
		get title() {
			return title;
		},
		get lines() {
			return log.lines;
		},
		get error() {
			return error;
		},

		start(name: string) {
			dismiss();
			const current = Symbol();
			session = current;
			title = name;

			function append(line: string) {
				if (session !== current) return;
				log.lines.push(line);
				log = { lines: log.lines };
			}

			return {
				get active() {
					return session === current;
				},
				append,
				onLine(data: unknown) {
					if (data && typeof data === 'object' && 'log' in data && typeof data.log === 'string') {
						append(data.log);
					}
				},
				fail(message: string) {
					if (session === current) error = message;
				},
				setOnClose(hook: () => void) {
					if (session === current) onClose = hook;
				}
			};
		},

		setCloseRequestHandler(handler: (confirm: () => void) => void) {
			requestClose = handler;
		}
	};
}

export const operationWatchStore = createOperationWatchStore();
export type OperationWatch = ReturnType<typeof operationWatchStore.start>;
