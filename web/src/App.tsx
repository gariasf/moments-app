import { cn } from "cn";
import { Clapperboard, Link2, Plus, Scissors } from "lucide-react";
import { useCallback, useEffect, useRef, useState } from "react";
import { Button } from "@/components/ui/button";
import { readAddress, type Screen } from "./address";
import { MomentMenu } from "./MomentMenu";
import { getJSON } from "./player";
import { Retrim } from "./Retrim";
import { goTo, Shell, Toolbar, useShell } from "./Shell";
import type { Place } from "./SourceBrowser";
import { Stats } from "./Stats";
import { anyOnItsWay, retrimBadge, retrimStatus, type Save } from "./saves";
import {
	onItsWay as linkIsOnItsWay,
	type ShareLink,
	tileShare,
} from "./shareLinks";
import { formatLength, Trimmer } from "./Trimmer";
import { useTabTitle } from "./title";

export function App() {
	const [screen, setScreen] = useState<Screen>(
		() => readAddress(location.search).screen,
	);
	const [retrimTitle, setRetrimTitle] = useState(
		() => readAddress(location.search).title,
	);
	const [place, setPlace] = useState<Place>({ path: "" });
	const openRetrim = (title: string, entry: "push" | "replace" = "push") => {
		goTo({ screen: "retrim", title }, entry);
		setScreen("retrim");
		setRetrimTitle(title);
	};
	const closeRetrim = () => {
		if (history.state?.pushed) return history.back();
		goTo({ screen: "library" }, "replace");
		setScreen("library");
	};
	return (
		<Shell
			screen={screen}
			onRetrim={(title) => openRetrim(title, "replace")}
			onScreenChange={(nextScreen, path) => {
				setScreen(nextScreen);
				setRetrimTitle(readAddress(location.search).title);
				if (path !== undefined) setPlace({ path });
			}}
		>
			{screen === "retrim" && retrimTitle ? (
				<Retrim key={retrimTitle} title={retrimTitle} onClose={closeRetrim} />
			) : screen === "library" ? (
				<Library onRetrim={openRetrim} />
			) : screen === "stats" ? (
				<Stats />
			) : (
				<Trimmer place={place} />
			)}
		</Shell>
	);
}

type Moment = {
	title: string;
	length: number;
	sourceName?: string;
	created: string;
	start: number;
	identity?: string;
	links?: ShareLink[];
};

function Library({ onRetrim }: { onRetrim: (title: string) => void }) {
	const {
		setLibrary,
		queue,
		setQueue,
		toggleQueued,
		play,
		missingTitle,
		playerOpen,
	} = useShell();
	useTabTitle("Library");
	const [moments, setMoments] = useState<Moment[]>();
	const [error, setError] = useState("");
	const [saves, setSaves] = useState<Save[]>([]); // in the order made
	const savesNow = useRef(saves);
	savesNow.current = saves;
	const pollsAsked = useRef(0);
	const newestApplied = useRef(0);
	const list = useCallback((signal?: AbortSignal) => {
		getJSON<Moment[]>("/api/moments", signal)
			.then(setMoments)
			.catch((error: Error) => {
				if (!signal?.aborted) setError(error.message);
			});
	}, []);
	const refresh = useCallback(async (signal?: AbortSignal) => {
		const asked = ++pollsAsked.current;
		const listed = await getJSON<Save[]>("/api/saves", signal).catch(
			() => undefined,
		);
		if (!listed) return;
		const done = savesNow.current.some(
			(save) => !listed.some((other) => other.id === save.id),
		);
		if (done) {
			// Unsignalled: the poll's abort, once no Save is left on its way, would cancel it.
			const library = await getJSON<Moment[]>("/api/moments").catch(
				() => undefined,
			);
			if (!library) return;
			setMoments(library);
		}
		if (asked < newestApplied.current) return;
		newestApplied.current = asked;
		setSaves(listed);
	}, []);
	const sendToSave = async (
		save: Save,
		action: string,
		method: string,
		suffix = "",
	) => {
		try {
			const response = await fetch(`/api/saves/${save.id}${suffix}`, {
				method,
			});
			if (response.ok) return true;
			if (response.status === 404 || response.status === 409) {
				refresh();
				return false;
			}
			throw new Error((await response.text()).trim());
		} catch (error) {
			setSaves((all) =>
				all.map((other) =>
					other.id === save.id
						? {
								...other,
								error: `${action} failed: ${(error as Error).message}`,
							}
						: other,
				),
			);
			return false;
		}
	};
	const retry = async (save: Save) => {
		if (await sendToSave(save, "Retry", "POST", "/retry")) refresh();
	};
	const dismiss = async (save: Save) => {
		if (await sendToSave(save, "Dismiss", "DELETE"))
			setSaves((all) => all.filter((other) => other.id !== save.id));
	};
	const momentListed = (save: Save) =>
		moments?.some((moment) => moment.title === save.title);
	const retryOrDismissLinks = (
		title: string,
		links: ShareLink[],
		action: "retry" | "dismiss",
	) =>
		Promise.allSettled(
			links.map((link) => {
				const linkUrl = `/api/moments/${encodeURIComponent(title)}/links/${link.token}`;
				return action === "retry"
					? fetch(`${linkUrl}/retry`, { method: "POST" })
					: fetch(linkUrl, { method: "DELETE" });
			}),
		).then(() => list());

	useEffect(() => {
		const abort = new AbortController();
		// Saves before Moments, or a Save done in between shows in neither.
		refresh(abort.signal).then(() => list(abort.signal));
		return () => abort.abort();
	}, [list, refresh]);
	useEffect(() => {
		if (moments) setLibrary(moments);
	}, [moments, setLibrary]);
	useEffect(() => {
		if (moments)
			setQueue((titles) =>
				titles.filter((title) =>
					moments.some((moment) => moment.title === title),
				),
			);
	}, [moments, setQueue]);
	const onItsWay = anyOnItsWay(saves);
	useEffect(() => {
		if (!onItsWay) return;
		const abort = new AbortController();
		const pollTimer = setInterval(() => refresh(abort.signal), 1000);
		return () => {
			clearInterval(pollTimer);
			abort.abort();
		};
	}, [onItsWay, refresh]);
	const anyLinkOnItsWay = !!moments?.some((moment) =>
		moment.links?.some(linkIsOnItsWay),
	);
	useEffect(() => {
		if (!anyLinkOnItsWay) return;
		const abort = new AbortController();
		const pollTimer = setInterval(() => list(abort.signal), 1000);
		return () => {
			clearInterval(pollTimer);
			abort.abort();
		};
	}, [anyLinkOnItsWay, list]);
	const playerWasOpen = useRef(false);
	useEffect(() => {
		if (playerWasOpen.current && !playerOpen) list();
		playerWasOpen.current = playerOpen;
	}, [playerOpen, list]);

	return (
		<>
			<Toolbar>
				<h1 className="font-heading text-lg">Library</h1>
				<span className="text-muted-foreground text-sm">Newest first</span>
			</Toolbar>
			{missingTitle && (
				<p
					role="status"
					className="mx-4 mt-4 rounded-md bg-muted px-3 py-2 text-sm md:mx-5"
				>
					{missingTitle} isn't in the Library. It may have been renamed or
					deleted in Files.
				</p>
			)}
			{error ? (
				<p role="alert" className="p-4 text-destructive text-sm">
					{error}
				</p>
			) : moments?.length === 0 && saves.length === 0 ? (
				<EmptyLibrary />
			) : (
				<ul className="grid grid-cols-[repeat(auto-fill,minmax(13rem,1fr))] gap-x-4 gap-y-5 p-4 pb-6 md:p-5">
					{saves
						.filter(
							(save) => !save.replaces || (moments && !momentListed(save)),
						)
						.toReversed()
						.map((save) => (
							<SaveTile
								key={`save ${save.id}`}
								save={save}
								onRetry={() => retry(save)}
								onDismiss={() => dismiss(save)}
							/>
						))}
					{moments?.map((moment) => {
						const place = queue.indexOf(moment.title) + 1;
						const retrim = saves.find(
							(save) => save.replaces && save.title === moment.title,
						);
						const share = tileShare(moment.links ?? []);
						const failedLinks = share.line?.failed;
						return (
							<li
								key={moment.title}
								className="group relative flex min-w-0 flex-col gap-1.5"
							>
								<button
									type="button"
									aria-label={`Play ${moment.title}`}
									onClick={() => play([moment.title])}
									className={cn(
										"relative aspect-video overflow-hidden rounded-lg bg-black outline-none ring-1 ring-foreground/5 focus-visible:ring-3 focus-visible:ring-ring/50",
										place > 0 && "ring-2 ring-primary",
									)}
								>
									<img
										src={`/api/moments/${encodeURIComponent(moment.title)}/poster?start=${moment.start}`}
										alt=""
										loading="lazy"
										onError={(event) => {
											event.currentTarget.hidden = true;
										}}
										className="size-full object-contain"
									/>
									<span className="absolute right-1.5 bottom-1.5 rounded bg-black/70 px-1.5 py-0.5 font-medium text-white text-xs tabular-nums">
										{formatLength(moment.length)}
									</span>
									{retrim && (
										<>
											<span
												className={cn(
													"absolute bottom-1.5 left-1.5 flex items-center gap-1 rounded px-1.5 py-0.5 font-medium text-white text-xs tabular-nums",
													retrim.state === "failed"
														? "bg-destructive"
														: "bg-black/70",
												)}
											>
												<Scissors className="size-3" />
												{retrimBadge(retrim)}
											</span>
											{retrim.state === "saving" && (
												<span
													className="absolute bottom-0 left-0 h-0.5 bg-primary transition-[width] duration-200"
													style={{ width: `${retrim.percent ?? 0}%` }}
												/>
											)}
										</>
									)}
								</button>
								<button
									type="button"
									aria-label={
										place > 0
											? `Remove ${moment.title} from the Queue, place ${place}`
											: `Add ${moment.title} to the Queue`
									}
									onClick={() => toggleQueued(moment.title)}
									className={cn(
										"absolute top-1.5 right-1.5 grid size-7 place-items-center rounded-md font-semibold text-xs tabular-nums outline-none focus-visible:ring-3 focus-visible:ring-ring/50",
										place > 0
											? "bg-primary text-primary-foreground"
											: "bg-black/70 text-white opacity-0 hover:bg-black/90 focus-visible:opacity-100 group-hover:opacity-100 pointer-coarse:opacity-100",
									)}
								>
									{place || <Plus className="size-4" />}
								</button>
								<div className="flex items-start gap-1">
									<div className="min-w-0 flex-1">
										<p
											title={moment.title}
											className="flex items-center gap-1.5 font-semibold text-sm"
										>
											<span className="truncate">{moment.title}</span>
											{share.mark && (
												<Link2
													role="img"
													aria-label={
														share.mark === "failed"
															? "A share link failed"
															: share.mark === "onItsWay"
																? "A share link is on its way"
																: "Shared"
													}
													className={cn(
														"size-3.5 shrink-0",
														share.mark === "failed"
															? "text-destructive"
															: "text-primary",
														share.mark === "onItsWay" && "animate-pulse",
													)}
												/>
											)}
										</p>
										{retrim?.state === "failed" ? (
											<TileActions
												onRetry={() => retry(retrim)}
												onDismiss={() => dismiss(retrim)}
												text={retrim.error}
											/>
										) : retrim ? (
											<p
												aria-live="polite"
												className="truncate text-muted-foreground text-xs tabular-nums"
											>
												{retrimStatus(retrim)}
											</p>
										) : failedLinks ? (
											<TileActions
												onRetry={() =>
													retryOrDismissLinks(
														moment.title,
														failedLinks,
														"retry",
													)
												}
												onDismiss={
													share.line?.dismissable
														? () =>
																retryOrDismissLinks(
																	moment.title,
																	failedLinks,
																	"dismiss",
																)
														: undefined
												}
												text={share.line?.text}
												failure
											/>
										) : share.line ? (
											<p
												aria-live="polite"
												className="truncate text-muted-foreground text-xs tabular-nums"
											>
												{share.line.text}
											</p>
										) : (
											moment.sourceName && (
												<p className="truncate text-muted-foreground text-xs">
													{moment.sourceName}
												</p>
											)
										)}
									</div>
									<MomentMenu
										title={moment.title}
										retrimOnItsWay={!!retrim}
										saved={!!moment.identity}
										links={moment.links}
										queued={place > 0}
										onPlay={() => play([moment.title])}
										onToggleQueue={() => toggleQueued(moment.title)}
										onRetrim={
											moment.identity ? () => onRetrim(moment.title) : undefined
										}
										onChanged={(renamedTo) => {
											if (renamedTo)
												setQueue((titles) =>
													titles.map((title) =>
														title === moment.title ? renamedTo : title,
													),
												);
											list();
										}}
									/>
								</div>
							</li>
						);
					})}
				</ul>
			)}
		</>
	);
}

function SaveTile({
	save,
	onRetry,
	onDismiss,
}: {
	save: Save;
	onRetry: () => void;
	onDismiss: () => void;
}) {
	const failed = save.state === "failed";
	return (
		<li className="flex min-w-0 flex-col gap-1.5">
			<div className="relative aspect-video overflow-hidden rounded-lg bg-black ring-1 ring-foreground/5">
				<img
					src={`/api/source/thumbnail?${new URLSearchParams({ path: save.path, at: save.start.toFixed(3) })}`}
					alt=""
					onError={(event) => {
						event.currentTarget.hidden = true;
					}}
					className="size-full object-contain opacity-25 grayscale"
				/>
				<span
					aria-live="polite"
					className="absolute inset-0 grid place-items-center font-semibold text-xs tabular-nums"
				>
					{failed ? (
						<span className="rounded-md bg-destructive/15 px-2 py-1 text-destructive">
							Save failed
						</span>
					) : save.state === "saving" ? (
						<span className="relative grid size-12 place-items-center">
							<svg
								viewBox="0 0 36 36"
								aria-hidden
								className="-rotate-90 absolute inset-0"
							>
								<circle
									cx="18"
									cy="18"
									r="15"
									fill="none"
									strokeWidth="3"
									className="stroke-foreground/10"
								/>
								<circle
									cx="18"
									cy="18"
									r="15"
									fill="none"
									strokeWidth="3"
									strokeLinecap="round"
									pathLength={100}
									strokeDasharray={`${save.percent ?? 0} 100`}
									className="stroke-primary"
								/>
							</svg>
							{save.percent ?? 0}%
						</span>
					) : (
						<span className="text-muted-foreground">Waiting</span>
					)}
				</span>
				<span className="absolute right-1.5 bottom-1.5 rounded bg-black/70 px-1.5 py-0.5 font-medium text-white text-xs tabular-nums">
					{formatLength(save.end - save.start)}
				</span>
			</div>
			<div className="min-w-0">
				<p title={save.title} className="truncate font-semibold text-sm">
					{save.title}
				</p>
				{failed ? (
					<TileActions
						onRetry={onRetry}
						onDismiss={onDismiss}
						text={save.error}
					/>
				) : (
					save.sourceName && (
						<p className="truncate text-muted-foreground text-xs">
							{save.sourceName}
						</p>
					)
				)}
			</div>
		</li>
	);
}

function TileActions({
	onRetry,
	onDismiss,
	text,
	failure = false,
}: {
	onRetry: () => void;
	onDismiss?: () => void;
	text?: string;
	failure?: boolean;
}) {
	return (
		<p className="flex items-baseline gap-3 text-xs">
			<Button
				variant="link"
				size="xs"
				onClick={onRetry}
				className="h-auto px-0 font-semibold"
			>
				Retry
			</Button>
			{onDismiss && (
				<Button
					variant="ghost"
					size="xs"
					onClick={onDismiss}
					className="h-auto px-0 font-normal text-muted-foreground hover:bg-transparent dark:hover:bg-transparent"
				>
					Dismiss
				</Button>
			)}
			<span
				title={text}
				className={cn(
					"min-w-0 truncate",
					failure ? "text-destructive" : "text-muted-foreground",
				)}
			>
				{text}
			</span>
		</p>
	);
}

function EmptyLibrary() {
	return (
		<main className="grid min-h-[70svh] place-items-center p-6 text-center">
			<div className="flex max-w-sm flex-col items-center gap-2">
				<Clapperboard className="mb-2 size-10 text-muted-foreground" />
				<h2 className="font-medium">No Moments yet</h2>
				<p className="text-balance text-muted-foreground text-sm">
					Mark a stretch of a video in the Trimmer and save it. It shows up
					here.
				</p>
			</div>
		</main>
	);
}
