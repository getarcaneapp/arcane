import type { Reporter, TestCase } from 'vite-plus/test/node';

interface FlakyEntry {
	name: string;
	errors: string[];
}

export default class FlakyReporter implements Reporter {
	private flaky: FlakyEntry[] = [];

	onTestCaseResult(testCase: TestCase) {
		if (!testCase.diagnostic()?.flaky) return;
		const result = testCase.result();
		const errors =
			result.state === 'passed' && result.errors
				? result.errors.map((err) => err.stack || err.message || JSON.stringify(err))
				: [];
		this.flaky.push({ name: testCase.fullName, errors });
	}

	onTestRunEnd() {
		if (this.flaky.length === 0) return;
		const details = this.flaky
			.map(({ name, errors }) =>
				errors.length > 0 ? `${name}\n${errors.map((e) => `  ${e}`).join('\n')}` : name
			)
			.join('\n\n');
		console.error(`Flaky tests passed only after a retry:\n${details}`);
		process.exitCode = 1;
	}
}
