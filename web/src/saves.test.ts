import assert from "node:assert/strict";
import { test } from "node:test";
import {
	afterPoll,
	madeFromSource,
	retrimBadge,
	retrimStatus,
	type Save,
	taken,
} from "./saves.ts";

const retrim: Save = {
	id: 3,
	path: "Films/Heat.mkv",
	start: 100,
	end: 250,
	title: "Heat",
	replaces: "2026-11-01T10:00:00.000Z",
	state: "waiting",
};

const waiting: Save = {
	id: 4,
	path: "Films/Heat.mkv",
	start: 300,
	end: 420,
	title: "Diner",
	state: "waiting",
};

test("a Save the server took after the poll was asked stays", () => {
	const took = { ...waiting, id: 5, answered: 1500 };
	const listed = [{ ...waiting, state: "saving" as const, percent: 20 }];
	assert.deepEqual(afterPoll([waiting, took], listed, 1000), {
		saves: [...listed, took],
		finished: false,
	});
});

test("a Save the server refused stays", () => {
	const refused: Save = {
		...waiting,
		id: -1,
		state: "failed",
		error: "no space",
		sent: "{}",
	};
	assert.deepEqual(afterPoll([refused], [], 1000), {
		saves: [refused],
		finished: false,
	});
});

test("a Save that left the list is finished", () => {
	assert.deepEqual(afterPoll([waiting], [], 1000), {
		saves: [],
		finished: true,
	});
	assert.deepEqual(afterPoll([{ ...waiting, answered: 500 }], [], 1000), {
		saves: [],
		finished: true,
	});
});

test("an answer older than the Saves on the page, landing last, changes nothing", () => {
	const shown: Save[] = [
		{ ...waiting, state: "saving", percent: 40 },
		{ ...waiting, id: 5, answered: 1500 },
		{ ...waiting, id: -1, state: "failed", error: "no space", sent: "{}" },
	];
	assert.deepEqual(afterPoll(shown, [shown[0]], 1000), {
		saves: shown,
		finished: false,
	});
});

test("marks equal to a made Moment's are taken, one frame off they are not", () => {
	const made = madeFromSource(
		[
			{
				title: "Heat",
				length: 150,
				created: "2026-11-01T10:00:00.000Z",
				start: 100,
				end: 250,
				last: 5999 / 24,
			},
		],
		[],
	);
	assert.equal(taken(made, { start: 100, end: 5999 / 24 }), true);
	assert.equal(taken(made, { start: 100, end: 5998 / 24 }), false);
});

test("a re-trim's badge reads Waiting, the percent or Failed", () => {
	assert.equal(retrimBadge(retrim), "Waiting");
	assert.equal(retrimBadge({ ...retrim, state: "saving", percent: 18 }), "18%");
	assert.equal(retrimBadge({ ...retrim, state: "saving" }), "0%");
	assert.equal(
		retrimBadge({ ...retrim, state: "failed", error: "no space" }),
		"Failed",
	);
});

test("under the title a re-trim says the Moment plays as it was until then", () => {
	assert.equal(
		retrimStatus({ ...retrim, state: "saving", percent: 18 }),
		"Re-trimming 18% · plays as it was until then",
	);
	assert.equal(
		retrimStatus(retrim),
		"Re-trim waiting · plays as it was until then",
	);
});
