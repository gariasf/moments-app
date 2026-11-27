export type ListedMoment = {
	title: string;
	created: string;
	sourceName?: string;
	sourcePath?: string;
	identity?: string;
};

export function madeIn(library: ListedMoment[], year: number) {
	const savedThisYear = library.filter(
		(moment) =>
			moment.identity && new Date(moment.created).getFullYear() === year,
	);
	const savedPerMonth = Array<number>(12).fill(0);
	for (const moment of savedThisYear)
		savedPerMonth[new Date(moment.created).getMonth()]++;
	const busiestSaved = Math.max(...savedPerMonth);
	return {
		moments: savedThisYear.map((moment) => moment.title),
		sources: new Set(
			savedThisYear.map((moment) => moment.sourceName ?? moment.sourcePath),
		).size,
		busiest:
			busiestSaved === 0
				? null
				: { month: savedPerMonth.indexOf(busiestSaved), saved: busiestSaved },
	};
}
