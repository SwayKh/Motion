// Stops the isolated test server (if Playwright has not already done so) and
// removes the temporary data/fixtures. It only ever touches MOTION_E2E_DIR.
const fs = require("fs");
const os = require("os");
const path = require("path");

function safeTestDir(value) {
  let resolved;
  try {
    resolved = fs.realpathSync(path.resolve(value));
  } catch (e) {
    resolved = path.resolve(value);
  }
  const tmp = fs.realpathSync(os.tmpdir());
  const allowed = [tmp, "/tmp", "/var/tmp"].some(
    (root) => resolved.startsWith(root + path.sep),
  );
  return allowed && resolved !== "/" && resolved !== os.homedir() ? resolved : null;
}

module.exports = async () => {
  const configured = process.env.MOTION_E2E_DIR || "/tmp/opencode/motion-e2e";
  const base = safeTestDir(configured);
  if (!base) {
    console.error(`Refusing to clean MOTION_E2E_DIR=${configured}: not a temporary directory`);
    return;
  }
  const pidFile = path.join(base, "server.pid");
  if (fs.existsSync(pidFile)) {
    const pid = Number(fs.readFileSync(pidFile, "utf8"));
    if (Number.isFinite(pid) && pid > 0) {
      try {
        process.kill(pid, "SIGTERM");
      } catch (e) {}
      await new Promise((resolve) => setTimeout(resolve, 1000));
      try {
        process.kill(pid, "SIGKILL");
      } catch (e) {}
    }
  }
  fs.rmSync(base, { recursive: true, force: true });
};
