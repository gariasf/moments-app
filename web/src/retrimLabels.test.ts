import assert from "node:assert/strict";
import { test } from "node:test";
import { retrimLabels } from "./retrimLabels.ts";

const old = { start: 100, end: 250.5 };

test("each edge says how far it moved from the Moment as it was", () => {
	const labels = retrimLabels(old, { start: 96.1, end: 250.5417 });
	assert.equal(labels.start, "3.9 s earlier");
	assert.equal(labels.end, "0.04 s later");
	const later = retrimLabels(old, { start: 112.3, end: 249.5 });
	assert.equal(later.start, "12.3 s later");
	assert.equal(later.end, "1 s earlier");
});

test("nothing has moved until an edge moves by a millisecond or more", () => {
	const unmoved = retrimLabels(old, { start: 100.0000004, end: 250.5 });
	assert.equal(unmoved.start, "as it was");
	assert.equal(unmoved.end, "as it was");
	assert.equal(unmoved.moved, false);
	assert.equal(retrimLabels(old, { start: 100, end: 250.51 }).moved, true);
	assert.equal(retrimLabels(old, { start: 99.99, end: 250.5 }).moved, true);
});

test("the button's length is the new stretch's", () => {
	assert.equal(retrimLabels(old, { start: 96.1, end: 246.1 }).length, 150);
});

test("a shrink trims off what the old stretch had beyond the new one", () => {
	assert.equal(
		retrimLabels({ start: 0, end: 36 }, { start: 4, end: 29 })
			.trimmedOffSeconds,
		11,
	);
});
