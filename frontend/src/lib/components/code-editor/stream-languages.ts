import type { StreamParser } from '@codemirror/language';
import { shell } from '@codemirror/legacy-modes/mode/shell';

const iniLiterals = new Set(['true', 'false', 'yes', 'no', 'on', 'off']);

export const ini: StreamParser<{ inValue: boolean }> = {
	name: 'ini',
	startState: () => ({ inValue: false }),
	token(stream, state) {
		if (stream.sol()) state.inValue = false;
		if (stream.eatSpace()) return null;

		if (stream.peek() === ';' || (!state.inValue && stream.peek() === '#')) {
			stream.skipToEnd();
			return 'comment';
		}

		if (state.inValue) {
			const commentStart = stream.string.indexOf(' ;', stream.pos);
			if (commentStart === -1) stream.skipToEnd();
			else stream.pos = commentStart;
			const value = stream.current().trim().toLowerCase();
			return iniLiterals.has(value) || !Number.isNaN(Number(value)) ? 'atom' : 'string';
		}

		if (stream.eat('[')) {
			stream.eatWhile((char) => char !== ']');
			stream.eat(']');
			return 'heading';
		}

		if (stream.eat('=') || stream.eat(':')) {
			state.inValue = true;
			return 'operator';
		}

		stream.eatWhile((char) => char !== '=' && char !== ':');
		return 'propertyName';
	},
	languageData: { commentTokens: { line: ';' } }
};

const dockerfileInstructions = new Set([
	'add',
	'arg',
	'cmd',
	'copy',
	'entrypoint',
	'env',
	'expose',
	'from',
	'healthcheck',
	'label',
	'maintainer',
	'onbuild',
	'run',
	'shell',
	'stopsignal',
	'user',
	'volume',
	'workdir'
]);

type DockerfileState = {
	tokens: unknown[];
	instruction: string;
	continued: boolean;
	heredoc: string;
	escape: string;
};

export const dockerfile: StreamParser<DockerfileState> = {
	name: 'dockerfile',
	startState: () => ({ tokens: [], instruction: '', continued: false, heredoc: '', escape: '\\' }),
	token(stream, state) {
		if (stream.sol()) {
			const line = stream.string.trim();
			if (state.heredoc) {
				if (line === state.heredoc) state.heredoc = '';
				stream.skipToEnd();
				return 'string';
			}
			if (line.startsWith('#')) {
				if (line.replaceAll(' ', '').toLowerCase() === '#escape=`') state.escape = '`';
				stream.skipToEnd();
				return 'comment';
			}
			if (!state.continued) {
				state.tokens = [];
				state.instruction = '';
			}
			state.continued = line.endsWith(state.escape);
		}

		if (state.tokens.length > 0) return shell.token(stream, state);
		if (stream.eatSpace()) return null;

		if (!state.instruction || state.instruction === 'onbuild') {
			stream.eatWhile((char) => char.trim() !== '');
			state.instruction = stream.current().toLowerCase();
			return dockerfileInstructions.has(state.instruction) ? 'keyword' : null;
		}

		const heredoc = stream.match(/^<<-?(["']?)(\w+)\1/);
		if (heredoc && heredoc !== true) {
			state.heredoc = heredoc[2] ?? '';
			return 'string';
		}

		const startsWord = stream.string.charAt(stream.pos - 1).trim() === '';
		if ((state.escape === '`' && stream.eat('`')) || (!startsWord && stream.eat('#'))) return null;

		const style = shell.token(stream, state);
		const word = stream.current().toLowerCase();
		if (startsWord && state.instruction === 'from' && word === 'as') return 'keyword';
		if (startsWord && state.instruction === 'healthcheck' && (word === 'cmd' || word === 'none')) {
			state.instruction = word;
			return 'keyword';
		}
		if (style === 'number' && (stream.peek() === '.' || stream.peek() === ':')) return null;
		return style;
	},
	languageData: { commentTokens: { line: '#' } }
};
