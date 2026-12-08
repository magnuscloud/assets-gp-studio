// Keeps this tab tied to the local server. When `gpstudio ui` is started
// again, the tab reloads itself instead of the launcher opening a new one;
// while the server is stopped, a strip says so.
import { useEffect, useState } from "react";
import { BROWSER_EDITION, watchServer, type ServerState } from "./api";

export default function ServerStatus() {
  const [state, setState] = useState<ServerState>("up");
  useEffect(() => (BROWSER_EDITION ? undefined : watchServer(setState)), []);
  if (state === "up") return null;
  return (
    <div className="server-down" role="status">
      {state === "down"
        ? <>GP Studio has stopped. Run the same command again and this tab reloads by itself.</>
        : <>GP Studio was restarted without this tab. Open the new link printed in the terminal.</>}
    </div>
  );
}
