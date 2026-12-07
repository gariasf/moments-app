import assert from "node:assert/strict";
import { test } from "node:test";
import { clock, formatLength } from "./format.ts";

test("A length rounds to the second and shows hours only from one", () => {
	assert.deepEqual([0, 59.5, 61, 3599.6, 3600, 3661].map(formatLength), [
		"0:00",
		"1:00",
		"1:01",
		"1:00:00",
		"1:00:00",
		"1:01:01",
	]);
});

test("A clock shows hours when the Source runs an hour or more, and hundredths when asked", () => {
	assert.deepEqual(
		[
			clock(62.25, 3599),
			clock(62.25, 3599, true),
			clock(62.25, 3600),
			clock(3723.75, 7200),
			clock(3723.75, 7200, true),
		],
		["01:02", "01:02.25", "00:01:02", "01:02:03", "01:02:03.75"],
	);
});
