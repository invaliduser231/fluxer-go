import {readFileSync} from 'node:fs';
import {createInterface} from 'node:readline';
import {pathToFileURL} from 'node:url';

const dir = process.argv[2];
const {default: load} = await import(pathToFileURL(`${dir}/libdave.js`));
const dave = await load({
	instantiateWasm(imports, done) {
		const module = new WebAssembly.Module(readFileSync(`${dir}/libdave.wasm`));
		done(new WebAssembly.Instance(module, imports), module);
	},
	print() {},
	printErr() {},
});

const version = 2;
const suite = 0xf100;
const codecs = [null, 'Opus', 'VP8', 'VP9', 'H264', 'H265', 'AV1'];
const members = new Map();
const sealers = new Map();
const openers = new Map();
let server;

const bytes = (text) => Array.from(Buffer.from(text ?? '', 'base64'));
const text = (value) => (value == null ? null : Buffer.from(value).toString('base64'));

function transform(frame, room, run) {
	const input = Buffer.from(frame, 'base64');
	const capacity = 2 * input.length + room;
	const pointer = dave._malloc(capacity);
	try {
		dave.HEAPU8.set(input, pointer);
		const written = run(pointer, input.length, capacity);
		return written === 0 ? null : text(dave.HEAPU8.slice(pointer, pointer + written));
	} finally {
		dave._free(pointer);
	}
}

const ratchet = (secret) => ({cipherSuite: suite, baseSecret: bytes(secret)});

const commands = {
	server: () => {
		server = new dave.ExternalSender(version, 1n);
		return text(server.MarshalledPackage());
	},
	add: ({group, epoch, data}) => text(server.AddProposal(BigInt(group), BigInt(epoch), bytes(data))),
	remove: ({group, epoch, leaf}) => text(server.RemoveProposal(BigInt(group), BigInt(epoch), leaf)),
	join: ({member, group, user, key, sender}) => {
		members.get(member)?.session.delete();
		const keys = new dave.TransientKeys();
		if (key != null && !keys.SetTransientPrivateKey(version, bytes(key))) {
			throw new Error('signing key refused');
		}
		const session = new dave.Session('fluxervoice', member, () => {});
		session.Init(version, BigInt(group), user, keys.GetTransientPrivateKey(version));
		session.SetExternalSender(bytes(sender));
		members.set(member, {session});
		return text(keys.GetTransientPublicKey(version));
	},
	keyPackage: ({member}) => text(members.get(member).session.GetMarshalledKeyPackage()),
	proposals: ({member, data, known}) => text(members.get(member).session.ProcessProposals(bytes(data), known)),
	commit: ({member, data}) => {
		const result = members.get(member).session.ProcessCommit(bytes(data));
		return result.failed ? 'failed' : result.ignored ? 'ignored' : 'applied';
	},
	welcome: ({member, data, known}) =>
		members.get(member).session.ProcessWelcome(bytes(data), known) == null ? 'failed' : 'applied',
	authenticator: ({member}) => text(members.get(member).session.GetLastEpochAuthenticator()),
	secret: ({member, user}) => {
		const key = members.get(member).session.GetKeyRatchet(user);
		if (key.cipherSuite !== suite) {
			throw new Error(`cipher suite ${key.cipherSuite}`);
		}
		return text(key.baseSecret);
	},
	seal: ({name, secret}) => {
		if (!sealers.has(name)) {
			sealers.set(name, new dave.OutboundEncryptor());
		}
		if (!sealers.get(name).SetKeyRatchet(ratchet(secret))) {
			throw new Error('ratchet refused');
		}
		return null;
	},
	open: ({name, secret}) => {
		if (!openers.has(name)) {
			openers.set(name, new dave.Decryptor());
		}
		openers.get(name).TransitionToKeyRatchet(ratchet(secret));
		return null;
	},
	encrypt: ({name, codec, data}) => {
		const lane = codec === 1 ? dave.OutboundLane.Microphone : dave.OutboundLane.CameraVideo;
		return transform(data, 256, (p, n, capacity) =>
			sealers.get(name).Encrypt(lane, dave.Codec[codecs[codec]], 1, p, n, capacity),
		);
	},
	decrypt: ({name, codec, data}) => {
		const media = codec === 1 ? dave.MediaType.Audio : dave.MediaType.Video;
		return transform(data, 0, (p, n, capacity) => openers.get(name).Decrypt(media, p, n, capacity));
	},
};

for await (const line of createInterface({input: process.stdin})) {
	const request = JSON.parse(line);
	let reply;
	try {
		reply = {value: commands[request.op](request)};
	} catch (error) {
		reply = {error: String(error?.message ?? error)};
	}
	process.stdout.write(`${JSON.stringify(reply)}\n`);
}
