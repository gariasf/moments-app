import assert from "node:assert/strict";
import { test } from "node:test";
import {
	countsText,
	endedLast,
	endsText,
	linkName,
	liveLinks,
	onItsWay,
	stateText,
	tileShare,
} from "./shareLinks.ts";

const made = "2026-11-12T09:30:00Z";
const now = new Date("2026-11-12T10:00:00Z");
const link = { made, expires: null, state: "live" };

test("a link on its way reads how far along it is", () => {
	const preparing = { ...link, state: "preparing", percent: 42 };
	const uploading = { ...link, state: "uploading", percent: 70 };
	assert.equal(stateText(preparing, now), "Preparing 42%");
	assert.equal(stateText(uploading, now), "Uploading 70%");
	assert.equal(stateText({ ...link, state: "preparing" }, now), "Preparing 0%");
	assert.equal(
		stateText({ ...link, state: "waiting" }, now),
		"Waiting to upload",
	);
	assert.ok(onItsWay(preparing) && onItsWay(uploading));
	assert.ok(onItsWay({ ...link, state: "waiting" }));
	assert.ok(!onItsWay(link));
});

test("a live link reads how long it has, in days on the calendar", () => {
	const evening = new Date(2026, 10, 12, 22);
	const expiring = (expires: Date) => ({ ...link, expires: expires.toJSON() });
	assert.equal(
		stateText(expiring(new Date(2026, 11, 12, 21)), evening),
		"Expires in 30 days",
	);
	assert.equal(
		stateText(expiring(new Date(2026, 10, 13, 1)), evening),
		"Expires tomorrow",
	);
	assert.equal(
		stateText(expiring(new Date(2026, 10, 12, 23)), evening),
		"Expires today",
	);
	assert.equal(stateText(link, evening), "Never expires");
});

test("a link past live reads how it ended, or what holds it", () => {
	const ended = "2026-11-03T08:00:00Z";
	const read = (state: string) => stateText({ ...link, state, ended }, now);
	assert.equal(read("revoking"), "Revoking, still live");
	assert.equal(read("revoked"), "Revoked 3 Nov");
	assert.equal(read("expired"), "Expired 3 Nov");
	assert.equal(read("failed"), "Failed");
	assert.equal(read("stale"), "Still plays the old trim");
});

test("a link reads what its Viewers did, or that nobody played it", () => {
	const counts = {
		plays: 3,
		watchedSeconds: 731,
		loops: 7,
		lastPlay: "2026-11-11T20:00:00Z",
	};
	assert.equal(
		countsText({ ...link, counts }, now),
		"3 Plays · 12 min · 7 Loops · yesterday",
	);
	assert.equal(
		countsText(
			{
				...link,
				counts: { ...counts, plays: 1, watchedSeconds: 41, loops: 1 },
			},
			now,
		),
		"1 Play · 41 s · 1 Loop · yesterday",
	);
	assert.equal(
		countsText(
			{
				...link,
				counts: { ...counts, watchedSeconds: 4000, lastPlay: now.toJSON() },
			},
			now,
		),
		"3 Plays · 1 h 7 min · 7 Loops · today",
	);
	assert.equal(
		countsText(
			{ ...link, counts: { ...counts, lastPlay: "2026-11-01T12:00:00Z" } },
			now,
		),
		"3 Plays · 12 min · 7 Loops · 1 Nov",
	);
	assert.equal(
		countsText(
			{
				...link,
				counts: { ...counts, watchedSeconds: 59.6, lastPlay: null },
			},
			now,
		),
		"3 Plays · 1 min · 7 Loops",
	);
	assert.equal(countsText(link, now), "Not played yet");
	assert.equal(
		countsText({ ...link, counts: { ...counts, plays: 0 } }, now),
		"Not played yet",
	);
	assert.equal(countsText({ ...link, state: "revoked" }, now), "Never played");
	assert.equal(countsText({ ...link, state: "expired" }, now), "Never played");
});

test("ended links go last, the most recently ended first", () => {
	const listed = [
		{ token: "new", state: "live" },
		{ token: "old-revoke", state: "revoked", ended: "2026-11-01T08:00:00Z" },
		{ token: "revoking", state: "revoking" },
		{ token: "recent-expiry", state: "expired", ended: "2026-11-09T08:00:00Z" },
		{ token: "old", state: "failed" },
	] as const;
	assert.deepEqual(
		endedLast(listed).map((link) => link.token),
		["new", "revoking", "old", "recent-expiry", "old-revoke"],
	);
});

test("a link reads its name, or the day it was made when it has none", () => {
	assert.equal(linkName({ name: "Mum", made }), "Mum");
	assert.equal(linkName({ made }), "Made 12 Nov");
});

test("a tile marks a failed link before one on its way before a live one", () => {
	const preparing = { ...link, state: "preparing", percent: 42 };
	const failed = { ...link, state: "failed" };
	const stale = { ...link, state: "stale" };
	assert.deepEqual(tileShare([]), { mark: undefined, line: undefined });
	assert.deepEqual(tileShare([{ ...link, state: "revoking" }]), {
		mark: undefined,
		line: undefined,
	});
	assert.deepEqual(tileShare([link]), { mark: "live", line: undefined });
	assert.deepEqual(tileShare([link, preparing]), {
		mark: "onItsWay",
		line: { text: "Share link: preparing 42%" },
	});
	assert.deepEqual(tileShare([{ ...link, state: "waiting" }]), {
		mark: "onItsWay",
		line: { text: "Share link: waiting to upload" },
	});
	assert.deepEqual(tileShare([preparing, failed, link]), {
		mark: "failed",
		line: { text: "Share link failed", failed: [failed], dismissable: true },
	});
	assert.deepEqual(tileShare([stale, preparing]), {
		mark: "failed",
		line: { text: "Share copy failed · plays the old trim", failed: [stale] },
	});
});

test("a shared Moment's delete names the live links it ends", () => {
	const mum = { ...link, name: "Mum" };
	assert.deepEqual(liveLinks([mum, { ...link, state: "preparing" }]), [mum]);
	assert.equal(endsText([mum]), "1 share link stops working: Mum.");
	assert.equal(
		endsText([mum, { ...link, state: "stale" }]),
		"2 share links stop working: Mum, Made 12 Nov.",
	);
});
