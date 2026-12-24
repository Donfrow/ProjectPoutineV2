const { readFileSync } = require("node:fs");
const { openInstalledPhysicalBrowser } = require("./installed-physical-browser-qa.cjs");

async function main() {
  const [configPath] = process.argv.slice(2);
  if (process.argv.length !== 3 || !configPath) throw new Error("Expected one disposable Call Later Chrome configuration file");
  const fixture = JSON.parse(readFileSync(configPath, "utf8"));
  const browser = await openInstalledPhysicalBrowser({ ...fixture, disposable: true, withSibling: true });
  try {
    const receipt = await browser.callLaterFromDisposableWrap({ attemptId: fixture.attemptId });
    process.stdout.write(JSON.stringify({ attemptId: fixture.attemptId, ...receipt }) + "\n");
  } finally {
    await browser.close();
  }
}

main().catch(error => {
  process.stderr.write(`Disposable Call Later Chrome qualification failed: ${error.message}\n`);
  process.exitCode = 1;
});
