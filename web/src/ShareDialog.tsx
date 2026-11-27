import { cn } from "cn";
import { Check, Copy, Link2 } from "lucide-react";
import { type MouseEvent, useEffect, useState } from "react";
import { Button } from "@/components/ui/button";
import {
	Dialog,
	DialogContent,
	DialogHeader,
	DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { getJSON, send } from "./player";
import {
	countsText,
	ended,
	endedLast,
	linkName,
	onItsWay,
	type ShareLink,
	stateText,
} from "./shareLinks";

type Expiry = "7d" | "30d" | "never";

const expiries: [Expiry, string][] = [
	["7d", "7 days"],
	["30d", "30 days"],
	["never", "Never"],
];

const COPIED_MS = 2000;
const POLL_MS = 1000;

const changing = (link: ShareLink) =>
	onItsWay(link) || link.state === "revoking";

// A text area outside the dialog loses the focus to it, so the copy selects nothing.
function copyFromTextArea(text: string, inside: Element) {
	const holder = document.createElement("textarea");
	holder.value = text;
	holder.readOnly = true;
	holder.className = "fixed top-0 left-0 opacity-0";
	inside.append(holder);
	holder.select();
	holder.setSelectionRange(0, text.length);
	const copied = document.execCommand("copy");
	holder.remove();
	return copied;
}

export function ShareDialog({
	title,
	open,
	onOpenChange,
}: {
	title: string;
	open: boolean;
	onOpenChange: (open: boolean) => void;
}) {
	return (
		<Dialog open={open} onOpenChange={onOpenChange}>
			<DialogContent className="max-h-[calc(100svh-2rem)] grid-cols-[minmax(0,1fr)] overflow-y-auto sm:max-w-lg">
				<DialogHeader>
					<DialogTitle className="truncate pr-8">Share “{title}”</DialogTitle>
				</DialogHeader>
				<Links key={title} title={title} />
			</DialogContent>
		</Dialog>
	);
}

function ExpiryChoices({
	value,
	onChange,
}: {
	value?: Expiry;
	onChange: (expiry: Expiry) => void;
}) {
	return (
		<fieldset className="flex rounded-lg bg-muted p-0.5">
			<legend className="sr-only">Expires in</legend>
			{expiries.map(([choice, label]) => (
				<button
					key={choice}
					type="button"
					aria-pressed={value === choice}
					onClick={() => onChange(choice)}
					className={cn(
						"rounded-md px-2.5 py-1 font-medium text-xs outline-none focus-visible:ring-3 focus-visible:ring-ring/50",
						value === choice
							? "bg-background shadow-sm"
							: "text-muted-foreground",
					)}
				>
					{label}
				</button>
			))}
		</fieldset>
	);
}

function Links({ title }: { title: string }) {
	const linksUrl = `/api/moments/${encodeURIComponent(title)}/links`;
	const [links, setLinks] = useState<ShareLink[]>();
	const [name, setName] = useState("");
	const [expiry, setExpiry] = useState<Expiry>("30d");
	const [problem, setProblem] = useState("");
	const [busy, setBusy] = useState(false);

	useEffect(() => {
		if (links && !links.some(changing)) return;
		const abort = new AbortController();
		const timer = setTimeout(
			() =>
				getJSON<ShareLink[]>(linksUrl, abort.signal)
					.then(setLinks)
					.catch((error: Error) => {
						if (error.name !== "AbortError") setProblem(error.message);
					}),
			links ? POLL_MS : 0,
		);
		return () => {
			clearTimeout(timer);
			abort.abort();
		};
	}, [linksUrl, links]);

	async function makeLink() {
		setBusy(true);
		setProblem("");
		try {
			const response = await send(linksUrl, {
				method: "POST",
				headers: { "Content-Type": "application/json" },
				body: JSON.stringify({ name, expiry }),
			});
			const made: ShareLink = await response.json();
			setLinks((listed) => [made, ...(listed ?? [])]);
			setName("");
			setExpiry("30d");
		} catch (error) {
			setProblem((error as Error).message);
		} finally {
			setBusy(false);
		}
	}

	async function act(token: string, path: string, request: RequestInit) {
		setProblem("");
		try {
			const response = await send(`${linksUrl}/${token}${path}`, request);
			const changed: ShareLink | undefined =
				response.status === 204 ? undefined : await response.json();
			setLinks((listed) =>
				changed
					? listed?.map((link) => (link.token === token ? changed : link))
					: listed?.filter((link) => link.token !== token),
			);
		} catch (error) {
			setProblem((error as Error).message);
		}
	}

	const change = (token: string, fields: { name?: string; expiry?: Expiry }) =>
		act(token, "", {
			method: "PATCH",
			headers: { "Content-Type": "application/json" },
			body: JSON.stringify(fields),
		});

	const now = new Date();
	return (
		<>
			<form
				className="grid gap-2.5"
				onSubmit={(event) => {
					event.preventDefault();
					makeLink();
				}}
			>
				<Input
					value={name}
					onChange={(event) => setName(event.currentTarget.value)}
					placeholder="Who is it for? Only you see this"
					aria-label="Name"
				/>
				<div className="flex flex-wrap items-center gap-2">
					<span className="text-muted-foreground text-xs">Expires in</span>
					<ExpiryChoices value={expiry} onChange={setExpiry} />
					<Button type="submit" disabled={busy} className="ml-auto">
						<Link2 />
						Make link
					</Button>
				</div>
				{problem && (
					<p role="alert" className="text-destructive text-sm">
						{problem}
					</p>
				)}
			</form>
			{links && links.length > 0 && (
				<ul className="-mx-4 -mb-4 max-h-[50svh] divide-y overflow-y-auto border-t">
					{endedLast(links).map((link) => (
						<Row
							key={link.token}
							link={link}
							now={now}
							rename={(newName) => change(link.token, { name: newName })}
							changeExpiry={(newExpiry) =>
								change(link.token, { expiry: newExpiry })
							}
							revoke={() => act(link.token, "/revoke", { method: "POST" })}
							retry={() => act(link.token, "/retry", { method: "POST" })}
							dismiss={() => act(link.token, "", { method: "DELETE" })}
						/>
					))}
				</ul>
			)}
		</>
	);
}

function Row({
	link,
	now,
	rename,
	changeExpiry,
	revoke,
	retry,
	dismiss,
}: {
	link: ShareLink;
	now: Date;
	rename: (name: string) => void;
	changeExpiry: (expiry: Expiry) => void;
	revoke: () => void;
	retry: () => void;
	dismiss: () => void;
}) {
	const [editing, setEditing] = useState<"name" | "expiry">();
	const [confirming, setConfirming] = useState(false);
	const [copied, setCopied] = useState(false);
	const failed = link.state === "failed" || link.state === "stale";
	const renamable = !ended(link) && link.state !== "revoking";

	async function copy(event: MouseEvent<HTMLElement>) {
		const address = link.address ?? "";
		const dialog = event.currentTarget.closest("[role=dialog]");
		const done =
			(await navigator.clipboard?.writeText(address).then(
				() => true,
				() => false,
			)) || copyFromTextArea(address, dialog ?? document.body);
		if (!done) return;
		setCopied(true);
		setTimeout(() => setCopied(false), COPIED_MS);
	}

	const nameClass = "min-w-0 truncate text-left font-semibold";
	const editableClass =
		"decoration-dotted underline-offset-4 outline-none hover:underline focus-visible:underline";
	return (
		<li
			className={cn(
				"grid grid-cols-[minmax(0,1fr)] gap-1.5 px-4 py-3",
				ended(link) && "opacity-55",
			)}
		>
			<div className="flex items-baseline gap-3">
				{editing === "name" ? (
					<input
						defaultValue={link.name}
						aria-label="Name"
						ref={(field) => field?.focus()}
						onBlur={(event) => {
							const newName = event.currentTarget.value.trim();
							if (newName !== (link.name ?? "")) rename(newName);
							setEditing(undefined);
						}}
						onKeyDown={(event) => {
							if (event.key === "Enter") event.currentTarget.blur();
						}}
						className="min-w-0 flex-1 border-b bg-transparent font-semibold outline-none"
					/>
				) : renamable ? (
					<button
						type="button"
						title="Rename"
						onClick={() => setEditing("name")}
						className={cn(nameClass, editableClass)}
					>
						{linkName(link)}
					</button>
				) : (
					<span className={nameClass}>{linkName(link)}</span>
				)}
				{link.state === "live" ? (
					<button
						type="button"
						title="Change when it expires"
						aria-expanded={editing === "expiry"}
						onClick={() =>
							setEditing(editing === "expiry" ? undefined : "expiry")
						}
						className={cn(
							"ml-auto shrink-0 text-muted-foreground text-xs tabular-nums",
							editableClass,
						)}
					>
						{stateText(link, now)}
					</button>
				) : (
					<span
						className={cn(
							"ml-auto shrink-0 text-xs tabular-nums",
							failed ? "text-destructive" : "text-muted-foreground",
						)}
					>
						{stateText(link, now)}
					</span>
				)}
			</div>
			{editing === "expiry" && link.state === "live" && (
				<div className="flex items-center gap-2">
					<ExpiryChoices
						onChange={(expiry) => {
							changeExpiry(expiry);
							setEditing(undefined);
						}}
					/>
					<span className="text-muted-foreground text-xs">from today</span>
				</div>
			)}
			{onItsWay(link) && (
				<span className="block h-1 overflow-hidden rounded-full bg-foreground/10">
					<span
						className={cn(
							"block h-full bg-primary transition-[width] duration-200",
							link.state === "waiting" && "animate-pulse",
						)}
						style={{
							width: `${link.state === "waiting" ? 100 : (link.percent ?? 0)}%`,
						}}
					/>
				</span>
			)}
			{failed && (
				<p className="text-destructive text-xs">
					{link.state === "stale"
						? `The new trim's share copy failed: ${link.error}`
						: `Failed: ${link.error}`}
				</p>
			)}
			<div className="flex min-h-7 flex-wrap items-center justify-end gap-1.5">
				{confirming ? (
					<>
						<span className="min-w-0 flex-1 text-xs">
							Revoke for good? Its URL never plays again.
						</span>
						<Button
							size="sm"
							variant="outline"
							onClick={() => setConfirming(false)}
						>
							Keep
						</Button>
						<Button
							size="sm"
							variant="destructive"
							onClick={() => {
								revoke();
								setConfirming(false);
							}}
						>
							Revoke
						</Button>
					</>
				) : (
					<>
						<span className="min-w-0 flex-1 truncate text-muted-foreground text-xs tabular-nums max-sm:basis-full">
							{onItsWay(link) || link.state === "failed"
								? "Can be copied once it is live"
								: countsText(link, now)}
						</span>
						{failed && (
							<Button size="sm" variant="outline" onClick={retry}>
								Retry
							</Button>
						)}
						{link.state === "failed" && (
							<Button size="sm" variant="ghost" onClick={dismiss}>
								Dismiss
							</Button>
						)}
						{(link.address || onItsWay(link)) && (
							<Button
								size="sm"
								variant="outline"
								disabled={!link.address}
								onClick={copy}
							>
								{copied ? <Check /> : <Copy />}
								{copied ? "Copied" : "Copy"}
							</Button>
						)}
						{link.address && (
							<Button
								size="sm"
								variant="ghost"
								onClick={() => setConfirming(true)}
							>
								Revoke
							</Button>
						)}
					</>
				)}
			</div>
		</li>
	);
}
