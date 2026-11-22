// Stops the isolated test server (if Playwright has not already done so) and
// removes the temporary data/fixtures. It only ever touches MOTION_E2E_DIR.
const fs = require("fs");
const path = require("path");

module.exports = async () => {
  const base = process.env.MOTION_E2E_DIR || "/tmp/opencode/motion-e2e";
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
