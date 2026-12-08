# macOS menu bar

A SwiftBar plugin displays the Veletta symbol and the number of active projects. With FY, Kannon and RedCarbon running, the count is 3. Stopping FY changes it to 2 and removes FY from the menu.

The first menu item opens the Veletta dashboard overview, including when the count is zero. Each active project has a submenu labeled with its project ID. The first item opens that project's dashboard at `/projects/<id>`.

The remaining submenu items open the same destinations as the project's dashboard. Use configured names for profile links and hostnames for HTTPS routes. Include Tilt when available. Show each URL once, preferring its configured name.

Refresh the count and menu every 15 seconds. Show 0 when all registered projects are confirmed inactive or the registry is empty. If the active count cannot be determined, show ? beside the Veletta symbol.

If route discovery fails for an active project, keep it in the count and retain its dashboard and configured links. Show “Route non disponibili” in that project's submenu and continue displaying the other projects normally.

## Installation

On macOS, run `make install` and select a plugin folder in SwiftBar. For working dashboard links, start the dashboard with `vlt service install` or run `vlt serve` on its default port. From the Veletta checkout, install the plugin in that folder:

```sh
ln -s "$PWD/swiftbar/veletta.15s.sh" "$(defaults read com.ameba.SwiftBar PluginDirectory)/veletta.15s.sh"
```

The plugin uses the same local registry as the CLI. Run `vlt service swiftbar` to inspect the menu output.
