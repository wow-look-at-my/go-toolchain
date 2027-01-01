// End-to-end cases for the Dependabot updater image in dependabot/Dockerfile.

import { strict as assert } from "node:assert";
import { execFileSync } from "node:child_process";
import * as fs from "node:fs";
import * as os from "node:os";
import * as path from "node:path";
import { test } from "node:test";

const image: string = process.env.DEPENDABOT_UPDATER_IMAGE ?? "";
if (image === "") throw new Error("DEPENDABOT_UPDATER_IMAGE names no updater image");

const forkMark = "godebug requires-go-toolchain=1";
const vulnerable = "github.com/klauspost/compress";
const orgRequire = "github.com/wow-look-at-my/go-containers v0.0.0 // go-toolchain:branch=master";

// The job a security update runs: one advisory, and the dependency it names.
const job = {
	job: {
		"package-manager": "go_modules",
		"allowed-updates": [{ "dependency-type": "direct", "update-type": "all" }],
		dependencies: [vulnerable],
		"security-advisories": [
			{ "dependency-name": vulnerable, "affected-versions": ["< 1.20.2"], "patched-versions": [], "unaffected-versions": [] },
		],
		"security-updates-only": true,
		source: { provider: "github", repo: "example/dependabot-fixture", directory: "/" },
	},
};

function writeTree(prefix: string, files: Record<string, string>): string {
	const dir = fs.mkdtempSync(path.join(os.tmpdir(), prefix));
	for (const [name, body] of Object.entries(files)) fs.writeFileSync(path.join(dir, name), body);
	return dir;
}

// runUpdater runs the Dependabot CLI over a module directory and answers the calls the updater recorded.
function runUpdater(moduleDir: string): string {
	const work = writeTree("dependabot-job-", { "job.json": JSON.stringify(job) });
	const output = path.join(work, "output.yml");
	execFileSync(
		"dependabot",
		["update", "-f", path.join(work, "job.json"), "--updater-image", image, "--skip-image-verification", "--local", moduleDir, "-o", output, "--timeout", "10m"],
		{ stdio: "inherit" },
	);
	return fs.readFileSync(output, "utf8");
}

// pullRequestGoMod answers the go.mod of the pull request the updater asked
// for.
function pullRequestGoMod(output: string): string {
	const calls = output.split(/^\s*- type: /m).slice(1);
	const pulls = calls.filter((call) => call.startsWith("create_pull_request"));
	assert.equal(pulls.length, 1, `the updater recorded ${pulls.length} create_pull_request calls:\n${output}`);
	const files = pulls[0].split(/^\s*- content: /m).slice(1);
	const goMods = files.filter((file) => /^\s*name: go\.mod$/m.test(file));
	assert.equal(goMods.length, 1, `the pull request carries ${goMods.length} go.mod files:\n${pulls[0]}`);
	console.log(`go.mod of the pull request:\n${goMods[0]}`);
	return goMods[0];
}

function assertPatched(goMod: string): void {
	assert.ok(goMod.includes(forkMark), "the go.mod of the pull request keeps the fork mark");
	assert.match(goMod, /github\.com\/klauspost\/compress v1\.20\.2\b/, "the dependency is at the lowest patched version");
	assert.ok(!goMod.includes("v1.19.1"), "the vulnerable version is gone");
}

test("every go the updater starts is the fork", () => {
	const said = execFileSync("docker", ["run", "--rm", "--entrypoint", "sh", image, "-c", "command -v go && go version"], { encoding: "utf8" });
	console.log(said);
	assert.match(said, /^\/opt\/go\/bin\/go$/m);
	assert.match(said, /cosmo/);
});

test("a security update patches a module that carries the fork mark", () => {
	const moduleDir = writeTree("dependabot-fixture-", {
		"go.mod": `module example.com/dependabot-fixture\n\ngo 1.24\n\n${forkMark}\n\nrequire ${vulnerable} v1.19.1\n`,
		"main.go": `package main\n\nimport "${vulnerable}/zstd"\n\nfunc main() {\n\t_, _ = zstd.NewWriter(nil)\n}\n`,
	});
	assertPatched(pullRequestGoMod(runUpdater(moduleDir)));
});

test("a security update keeps an org require on its placeholder", () => {
	const moduleDir = writeTree("dependabot-org-fixture-", {
		"go.mod": `module example.com/dependabot-org-fixture\n\ngo 1.24\n\n${forkMark}\n\nrequire ${vulnerable} v1.19.1\n\nrequire ${orgRequire}\n`,
		"main.go": `package main\n\nimport (\n\t"${vulnerable}/zstd"\n\t"github.com/wow-look-at-my/go-containers/set"\n)\n\nfunc main() {\n\t_, _ = zstd.NewWriter(nil)\n\t_ = set.Of(1)\n}\n`,
	});
	const goMod = pullRequestGoMod(runUpdater(moduleDir));
	assertPatched(goMod);
	assert.ok(goMod.includes(orgRequire), "the org require keeps its placeholder and its branch name");
});
