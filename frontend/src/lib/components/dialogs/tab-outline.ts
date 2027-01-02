import type { Attachment } from 'svelte/attachments';
import { on } from 'svelte/events';

type Point = [x: number, y: number];

const squircleControl = 0.0909;
const roundControl = 0.4477;
const glowRadius = 240;

function roundedPath(points: Point[], radius: number, control: number): string {
	return points
		.map((point, index) => {
			const previous = points[index - 1];
			const next = points[index + 1];
			if (!previous) return `M${point.join(' ')}`;
			if (!next) return `L${point.join(' ')}`;
			const distance = (target: Point) => Math.hypot(target[0] - point[0], target[1] - point[1]);
			const toward = (target: Point, length: number) => {
				const ratio = length / (distance(target) || 1);
				return `${point[0] + (target[0] - point[0]) * ratio} ${point[1] + (target[1] - point[1]) * ratio}`;
			};
			const size = Math.min(radius, distance(previous) / 2, distance(next) / 2);
			return `L${toward(previous, size)}C${toward(previous, size * control)} ${toward(next, size * control)} ${toward(next, size)}`;
		})
		.join('');
}

function outlinePoints(node: HTMLElement, list: HTMLElement): Point[] {
	const { offsetWidth: width, offsetHeight: height } = node;
	const start = 0.5;
	if (list.offsetWidth === 0) {
		return [
			[0, start],
			[width, start]
		];
	}

	const frame = node.getBoundingClientRect();
	const scale = frame.width / width || 1;
	const x = (value: number) => Math.round((value - frame.left) / scale) + 0.5;
	const y = (value: number) => Math.round((value - frame.top) / scale) + 0.5;
	const rail = list.getBoundingClientRect();
	const tab = list.querySelector('[aria-current="true"]')?.getBoundingClientRect();

	if (getComputedStyle(node).flexDirection === 'column') {
		const edge = y(rail.bottom) - 1;
		const left = tab ? x(tab.left) : width;
		const right = tab ? x(tab.right) - 1 : width;
		if (left >= width || right <= start) {
			return [
				[0, edge],
				[width, edge]
			];
		}
		const opening: Point[] =
			left <= start
				? [[0, start]]
				: [
						[0, edge],
						[left, edge],
						[left, start]
					];
		const closing: Point[] =
			right >= width
				? [[width, start]]
				: [
						[right, start],
						[right, edge],
						[width, edge]
					];
		return [...opening, ...closing];
	}

	const edge = x(rail.right) - 1;
	const corner: Point[] = [
		[width, start],
		[edge, start]
	];
	const top = tab ? y(tab.top) : height;
	const bottom = tab ? y(tab.bottom) - 1 : height;
	if (!tab || top >= height || bottom <= start) return [...corner, [edge, height]];
	const left = x(tab.left);
	const opening: Point[] =
		top <= start
			? [
					[width, start],
					[left, start]
				]
			: [...corner, [edge, top], [left, top]];
	const closing: Point[] =
		bottom >= height - 2
			? [[left, height]]
			: [
					[left, bottom],
					[edge, bottom],
					[edge, height]
				];
	return [...opening, ...closing];
}

function coversAnotherRow(row: Element, list: Element): boolean {
	const { top, bottom, left, right } = row.getBoundingClientRect();
	return [...list.children].some((candidate) => {
		const other = candidate.getBoundingClientRect();
		return (
			candidate !== row &&
			other.top < bottom - 1 &&
			other.bottom > top + 1 &&
			other.left < right - 1 &&
			other.right > left + 1
		);
	});
}

export function createTabOutlineAttachment(track: () => unknown): Attachment<HTMLElement> {
	return (node) => {
		void track();
		const list = node.querySelector('ul');
		const svg = node.querySelector<SVGSVGElement>(':scope > svg');
		const glow = svg?.querySelector('radialGradient');
		if (!list || !svg || !glow) return;
		const paths = svg.querySelectorAll('path');
		const control = CSS.supports('corner-shape', 'squircle') ? squircleControl : roundControl;
		const draw = () => {
			const radius = Number.parseFloat(getComputedStyle(svg).borderTopLeftRadius) || 0;
			const outline = roundedPath(outlinePoints(node, list), radius, control);
			for (const path of paths) path.setAttribute('d', outline);

			const row = list.querySelector('[aria-current="true"]')?.closest('li');
			const tab = row?.getBoundingClientRect();
			const frame = node.getBoundingClientRect();
			row?.toggleAttribute('data-stuck', coversAnotherRow(row, list));
			glow.setAttribute('r', tab?.width ? String(glowRadius) : '0');
			if (!tab) return;
			glow.setAttribute('cx', String(tab.left + tab.width / 2 - frame.left));
			glow.setAttribute('cy', String(tab.top + tab.height / 2 - frame.top));
		};
		const observer = new ResizeObserver(draw);
		for (const element of [node, ...list.querySelectorAll('button')]) observer.observe(element);
		const stopScroll = on(list, 'scroll', draw);
		draw();
		return () => {
			observer.disconnect();
			stopScroll();
		};
	};
}
