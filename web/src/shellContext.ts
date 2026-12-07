import { createContext, useContext, useEffect } from "react";
import { type Address, readAddress, urlOf } from "./address";
import type { Moment } from "./api";
import type { Uploading } from "./upload";

export type LeaveGuard = (leave: () => void) => void;

export const ShellContext = createContext({
	openMenu: () => {},
	library: undefined as Moment[] | undefined,
	setLibrary: (_moments: Moment[]) => {},
	leaveGuard: { current: undefined } as { current?: LeaveGuard },
	queue: [] as string[],
	setQueue: (_update: (titles: string[]) => string[]) => {},
	toggleQueued: (_title: string) => {},
	play: (_titles: string[]) => {},
	uploading: undefined as Uploading | undefined,
	upload: (_file: File) => {},
	uploadError: "",
	setUploadError: (_error: string) => {},
	uploadCount: 0,
	missingTitle: undefined as string | undefined,
	sharingSetUp: false,
	playerOpen: false,
});

export const currentAddress = () => readAddress(location.search);

export function goTo(address: Address, entry: "push" | "replace") {
	const url = urlOf(address);
	if (url === location.pathname + location.search) return;
	if (entry === "push") history.pushState({ pushed: true }, "", url);
	else history.replaceState(history.state, "", url);
}

export const useShell = () => useContext(ShellContext);

export function useLeaveGuard(guard?: LeaveGuard) {
	const { leaveGuard } = useShell();
	useEffect(() => {
		leaveGuard.current = guard;
		return () => {
			leaveGuard.current = undefined;
		};
	});
}
