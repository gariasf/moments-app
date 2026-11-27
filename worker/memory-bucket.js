export class MemoryBucket {
	objects = new Map();
	etags = new Map();
	reads = [];
	refusedPuts = 0;
	uploads = 0;

	// Stores before its first await, so setup may call it without awaiting.
	async put(key, value, options = {}) {
		const conditions = new Headers(options.onlyIf);
		const etag = this.etags.get(key);
		const ifMatch = conditions.get("If-Match");
		const ifNoneMatch = conditions.get("If-None-Match");
		if (
			(ifMatch !== null && `"${etag}"` !== ifMatch) ||
			(ifNoneMatch === "*" && etag !== undefined)
		) {
			this.refusedPuts++;
			return null;
		}
		this.uploads++;
		this.etags.set(key, `etag-${this.uploads}`);
		this.objects.set(
			key,
			typeof value === "string" ? new TextEncoder().encode(value) : value,
		);
		return { key };
	}

	delete(key) {
		this.objects.delete(key);
		this.etags.delete(key);
	}

	text(key) {
		return new TextDecoder().decode(this.objects.get(key));
	}

	async head(key) {
		this.reads.push(key);
		const bytes = this.objects.get(key);
		return bytes ? { key, size: bytes.length } : null;
	}

	async get(key, options = {}) {
		this.reads.push(key);
		const bytes = this.objects.get(key);
		if (!bytes) return null;
		const { offset = 0, length = bytes.length - offset } = options.range ?? {};
		if (offset + length > bytes.length)
			throw new Error("range past the object's end");
		const slice = bytes.slice(offset, offset + length);
		const etag = this.etags.get(key);
		return {
			key,
			etag,
			httpEtag: `"${etag}"`,
			size: bytes.length,
			body: new Blob([slice]).stream(),
			text: async () => new TextDecoder().decode(slice),
			json: async () => JSON.parse(new TextDecoder().decode(slice)),
		};
	}

	list() {
		throw new Error("the bucket is never listed");
	}
}
