import assert from "node:assert/strict";
import { test } from "node:test";
import { retrimBadge, retrimStatus, type Save } from "./saves.ts";

const retrim: Save = {
	id: 3,
	path: "Films/Heat.mkv",
	start: 100,
	end: 250,
	title: "Heat",
	replaces: "2026-11-01T10:00:00.000Z",
	state: "waiting",
};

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
