import { cn } from "cn";
import { ChartNoAxesColumn, ChevronLeft, ChevronRight } from "lucide-react";
import { type ReactNode, useEffect, useState } from "react";
import { Button } from "@/components/ui/button";
import { readAddress } from "./address";
import { type ListedMoment, madeIn } from "./made";
import { getJSON } from "./player";
import { goTo, type LibraryMoment, Toolbar, useShell } from "./Shell";
import { useTabTitle } from "./title";

type YearStats = {
	years: number[];
	watchedSeconds: number;
	moments: number;
	plays: number;
	secondsPerPlay: number;
	loops: number;
	loopsPerPlay: number;
	daysWatched: number;
	days: number;
	wall: { title: string; plays: number; watchedSeconds: number }[];
	source: {
		name: string;
		plays: number;
		watchedSeconds: number;
		moments: string[];
		next: { name: string; plays: number; watchedSeconds: number }[];
	} | null;
	longestStay: {
		title: string;
		started: string;
		watchedSeconds: number;
		loops: number;
	} | null;
	when: { hour: number; weekday: string } | null;
	streak: { days: number; from: string; to: string; played: string[] } | null;
};

const statementClass =
	"text-balance font-heading text-3xl leading-[1.1] md:text-4xl";

const formatDay = (day: string) =>
	new Date(day).toLocaleString("en", {
		day: "numeric",
		month: "long",
		timeZone: "UTC",
	});

function formatDuration(seconds: number) {
	const minutes = Math.round(seconds / 60);
	if (minutes < 1) return `${Math.round(seconds)} s`;
	if (minutes < 60) return `${minutes} min`;
	const hours = Math.floor(minutes / 60);
	return hours >= 100 || minutes % 60 === 0
		? `${Math.round(minutes / 60).toLocaleString("en")} h`
		: `${hours} h ${minutes % 60} min`;
}

const count = (value: number, noun: string) =>
	`${value.toLocaleString("en")} ${noun}${value === 1 ? "" : "s"}`;

export function Stats() {
	const { play, setLibrary } = useShell();
	useTabTitle("Stats");
	const runningYear = new Date().getFullYear();
	const [year, setYear] = useState(
		() => readAddress(location.search).year ?? runningYear,
	);
	const [shown, setShown] = useState<{
		year: number;
		stats: YearStats;
		library: (ListedMoment & LibraryMoment)[];
	}>();
	const [error, setError] = useState("");

	useEffect(() => {
		goTo({ ...readAddress(location.search), year }, "replace");
		const abort = new AbortController();
		Promise.all([
			getJSON<YearStats>(`/api/stats?year=${year}`, abort.signal),
			getJSON<(ListedMoment & LibraryMoment)[]>("/api/moments", abort.signal),
		])
			.then(([stats, library]) => {
				setError("");
				setShown({ year, stats, library });
				setLibrary(library);
			})
			.catch((error: Error) => {
				if (!abort.signal.aborted) setError(error.message);
			});
		return () => abort.abort();
	}, [year, setLibrary]);

	const years = [
		...new Set([...(shown?.stats.years ?? []), runningYear, year]),
	].sort((first, second) => first - second);
	const yearIndex = years.indexOf(year);
	return (
		<>
			<Toolbar>
				<h1 className="font-heading text-lg">Stats</h1>
				{shown && shown.stats.years.length > 0 && (
					<div className="ml-auto flex items-center gap-1">
						<Button
							variant="ghost"
							size="icon-sm"
							aria-label="Earlier year"
							disabled={yearIndex === 0}
							onClick={() => setYear(years[yearIndex - 1])}
						>
							<ChevronLeft />
						</Button>
						<span className="min-w-12 text-center font-semibold text-sm tabular-nums">
							{year}
						</span>
						<Button
							variant="ghost"
							size="icon-sm"
							aria-label="Later year"
							disabled={yearIndex === years.length - 1}
							onClick={() => setYear(years[yearIndex + 1])}
						>
							<ChevronRight />
						</Button>
					</div>
				)}
			</Toolbar>
			{error ? (
				<p role="alert" className="p-4 text-destructive text-sm">
					{error}
				</p>
			) : !shown ? null : shown.stats.years.length === 0 ? (
				<EmptyStats />
			) : (
				<Year
					{...shown}
					running={shown.year === runningYear}
					onPlay={(title) => play([title])}
				/>
			)}
		</>
	);
}

function Year({
	year,
	stats,
	library,
	running,
	onPlay,
}: {
	year: number;
	stats: YearStats;
	library: ListedMoment[];
	running: boolean;
	onPlay: (title: string) => void;
}) {
	const made = madeIn(library, year);
	const { source, longestStay: stay, when, streak } = stats;
	const counts = [
		{
			label: "Plays",
			value: stats.plays.toLocaleString("en"),
			detail: `${formatDuration(stats.secondsPerPlay)} each on average`,
		},
		{
			label: "Loops",
			value: stats.loops.toLocaleString("en"),
			detail: `about ${stats.loopsPerPlay.toLocaleString("en", { maximumFractionDigits: 1 })} a Play`,
		},
		{
			label: "Days watched",
			value: stats.daysWatched.toLocaleString("en"),
			detail: `of ${stats.days}`,
		},
		{
			label: "Moments saved",
			value: made.moments.length.toLocaleString("en"),
			detail: `from ${count(made.sources, "Source")}`,
		},
	];
	return (
		<main className="mx-auto flex w-full max-w-6xl flex-col gap-20 px-4 pt-16 pb-40 md:px-5">
			<Chapter kicker={`${year} in Moments${running ? ", so far" : ""}`}>
				<h2 className="text-balance font-heading text-5xl leading-[1.05] md:text-7xl">
					{stats.plays === 0
						? "Nothing played."
						: `${formatDuration(stats.watchedSeconds)} inside ${count(stats.moments, "Moment")}.`}
				</h2>
				<dl className="mt-6 grid grid-cols-2 gap-x-6 gap-y-8 md:grid-cols-4">
					{counts.map((shownCount) => (
						<div key={shownCount.label}>
							<dt className="text-muted-foreground text-xs">
								{shownCount.label}
							</dt>
							<dd className="mt-1 font-heading text-3xl">{shownCount.value}</dd>
							<dd className="mt-1 text-muted-foreground text-xs">
								{shownCount.detail}
							</dd>
						</div>
					))}
				</dl>
			</Chapter>
			{stats.wall.length > 0 && (
				<Chapter kicker="The ones you came back to most">
					<ul className="grid grid-cols-6 gap-2 md:grid-cols-12 md:gap-3">
						{stats.wall.map((row, place) => (
							<li
								key={row.title}
								className={
									place === 0
										? "col-span-6 md:row-span-2"
										: place < 5
											? "col-span-3"
											: "col-span-3 md:col-span-2"
								}
							>
								<button
									type="button"
									aria-label={`Play ${row.title}`}
									onClick={() => onPlay(row.title)}
									className={cn(
										"relative block aspect-video w-full overflow-hidden rounded-lg bg-black outline-none ring-1 ring-foreground/5 focus-visible:ring-3 focus-visible:ring-ring/50",
										place === 0 && "md:aspect-auto md:h-full",
									)}
								>
									<Poster title={row.title} />
									<span className="absolute inset-x-0 bottom-0 flex flex-col bg-linear-to-t from-black/90 to-transparent p-2 pt-10 text-left text-white">
										<span
											className={cn(
												"truncate font-heading",
												place === 0
													? "text-2xl md:text-3xl"
													: place < 5
														? "text-sm md:text-lg"
														: "text-sm",
											)}
										>
											{place + 1}. {row.title}
										</span>
										<span className="truncate text-white/75 text-xs tabular-nums md:text-sm">
											{count(row.plays, "Play")}
											{place < 5 && ` · ${formatDuration(row.watchedSeconds)}`}
										</span>
									</span>
								</button>
							</li>
						))}
					</ul>
				</Chapter>
			)}
			<div className="grid grid-cols-1 gap-x-16 gap-y-20 md:grid-cols-2">
				{source && (
					<Chapter kicker="The Source you returned to">
						<div>
							<h2 className={statementClass}>{source.name}</h2>
							<p className="mt-2 text-muted-foreground">
								{count(source.moments.length, "Moment")} ·{" "}
								{count(source.plays, "Play")} ·{" "}
								{formatDuration(source.watchedSeconds)}
							</p>
						</div>
						<PosterStrip titles={source.moments} onPlay={onPlay} />
						<ol className="flex flex-col gap-2 text-sm">
							{source.next.map((next, index) => (
								<li key={next.name} className="flex items-baseline gap-3">
									<span className="w-5 shrink-0 text-right font-heading text-muted-foreground">
										{index + 2}
									</span>
									<span className="min-w-0 flex-1 truncate font-semibold">
										{next.name}
									</span>
									<span className="shrink-0 text-muted-foreground tabular-nums">
										{count(next.plays, "Play")} ·{" "}
										{formatDuration(next.watchedSeconds)}
									</span>
								</li>
							))}
						</ol>
					</Chapter>
				)}
				{stay && (
					<Chapter kicker="The longest stay">
						<h2 className={statementClass}>
							{count(stay.loops, "Loop")} in one sitting.
						</h2>
						<button
							type="button"
							aria-label={`Play ${stay.title}`}
							onClick={() => onPlay(stay.title)}
							className="aspect-video overflow-hidden rounded-xl bg-black outline-none ring-1 ring-foreground/10 focus-visible:ring-3 focus-visible:ring-ring/50"
						>
							<Poster title={stay.title} />
						</button>
						<div>
							<p className="font-semibold">{stay.title}</p>
							<p className="text-muted-foreground text-sm">
								{formatDay(`${stay.started}Z`)}, from{" "}
								{stay.started.slice(11, 16)} ·{" "}
								{formatDuration(stay.watchedSeconds)}
							</p>
						</div>
					</Chapter>
				)}
				{when && (
					<Chapter kicker="When">
						<h2 className={statementClass}>
							Most Plays begin around {when.hour}:00. {when.weekday}s most of
							all.
						</h2>
					</Chapter>
				)}
				{streak && (
					<Chapter kicker="The longest streak">
						<h2 className={statementClass}>
							{count(streak.days, "day")} in a row.
						</h2>
						<p className="text-muted-foreground">
							{formatDay(streak.from)} to {formatDay(streak.to)}.
						</p>
						<YearCalendar year={year} streak={streak} />
					</Chapter>
				)}
			</div>
			{made.busiest && (
				<Chapter kicker="Made">
					<h2 className={statementClass}>
						{new Date(year, made.busiest.month).toLocaleString("en", {
							month: "long",
						})}{" "}
						was the busiest month, with {made.busiest.saved} saved.
					</h2>
					<PosterStrip titles={made.moments} onPlay={onPlay} />
				</Chapter>
			)}
		</main>
	);
}

function PosterStrip({
	titles,
	onPlay,
}: {
	titles: string[];
	onPlay: (title: string) => void;
}) {
	return (
		<ul className="-mx-4 flex gap-2 overflow-x-auto px-4 pb-2 md:-mx-5 md:px-5">
			{titles.map((title) => (
				<li key={title} className="shrink-0">
					<button
						type="button"
						aria-label={`Play ${title}`}
						title={title}
						onClick={() => onPlay(title)}
						className="block aspect-video w-36 overflow-hidden rounded-md bg-black outline-none focus-visible:ring-3 focus-visible:ring-ring/50"
					>
						<Poster title={title} />
					</button>
				</li>
			))}
		</ul>
	);
}

function YearCalendar({
	year,
	streak,
}: {
	year: number;
	streak: NonNullable<YearStats["streak"]>;
}) {
	const played = new Set(streak.played);
	const days = Array.from({ length: 366 }, (_, index) =>
		new Date(Date.UTC(year, 0, index + 1)).toISOString().slice(0, 10),
	).filter((day) => day.startsWith(String(year)));
	const blanks = (new Date(days[0]).getUTCDay() + 6) % 7;
	const weeks = Math.ceil((blanks + days.length) / 7);
	return (
		<div
			role="img"
			aria-label={`${count(played.size, "day")} with a Play in ${year}`}
			className="flex flex-col gap-1.5"
		>
			<div className="relative h-4 text-muted-foreground text-xs leading-4">
				{Array.from({ length: 12 }, (_, month) => month).map((month) => (
					<span
						key={month}
						className="absolute"
						style={{
							left: `${(Math.floor((blanks + days.indexOf(`${year}-${String(month + 1).padStart(2, "0")}-01`)) / 7) / weeks) * 100}%`,
						}}
					>
						{new Date(year, month).toLocaleString("en", { month: "narrow" })}
					</span>
				))}
			</div>
			<div className="grid auto-cols-fr grid-flow-col grid-rows-7 gap-px md:gap-0.5">
				{Array.from({ length: blanks }, (_, blank) => blank).map((blank) => (
					<div key={blank} />
				))}
				{days.map((day) => (
					<div
						key={day}
						className={cn(
							"aspect-square rounded-[2px]",
							played.has(day) ? "bg-primary" : "bg-muted",
							day >= streak.from &&
								day <= streak.to &&
								"shadow-[inset_0_0_0_1px_var(--foreground)]",
						)}
					/>
				))}
			</div>
		</div>
	);
}

function Poster({ title }: { title: string }) {
	return (
		<img
			src={`/api/moments/${encodeURIComponent(title)}/poster`}
			alt=""
			loading="lazy"
			onError={(event) => {
				event.currentTarget.hidden = true;
			}}
			className="size-full object-cover"
		/>
	);
}

function Chapter({
	kicker,
	children,
}: {
	kicker: string;
	children: ReactNode;
}) {
	return (
		<section className="flex flex-col gap-4">
			<p className="font-semibold text-muted-foreground text-xs uppercase tracking-wider">
				{kicker}
			</p>
			{children}
		</section>
	);
}

function EmptyStats() {
	return (
		<main className="grid min-h-[70svh] place-items-center p-6 text-center">
			<div className="flex max-w-sm flex-col items-center gap-2">
				<ChartNoAxesColumn className="mb-2 size-10 text-muted-foreground" />
				<h2 className="font-medium">Nothing played yet</h2>
				<p className="text-balance text-muted-foreground text-sm">
					Play a Moment from the Library. Each Play counts here from then on.
				</p>
			</div>
		</main>
	);
}
