import { usePreferences } from "../lib/preferences";
import { Link } from "react-router";
import { Layers, Activity, List, Settings } from "lucide-react";
import brandMark from "../assets/stackharbor-mark.png";
import { NavigationMenu, NavigationMenuList, NavigationMenuItem, NavigationMenuLink } from "../components/ui/navigation-menu";
const navigation = [
  {name: "Applications", path: "/", icon: List},
  {name: "Workspaces", path: "/workspaces", icon: Layers},
  {name: "Operations", path: "/operations", icon: Activity},
];
export function Sidebar({page, collapsed}: {page: string; collapsed: boolean}) {
  const {t: tr} = usePreferences();
  return (
      <aside id="app-sidebar" className="sidebar">
        <header className="sidebar-header">
        <Link to="/" className="brand" aria-label={tr("StackHarbor home")} title={collapsed ? "StackHarbor" : undefined}>
          <img src={brandMark} alt="" />
          <span>{tr("StackHarbor")}</span>
        </Link>
        </header>
        <NavigationMenu viewport={false} className="console-nav">
          <NavigationMenuList>
            {navigation.map((item) => (
              <NavigationMenuItem key={item.name}>
                <NavigationMenuLink asChild>
                  <Link
                    to={item.path}
                    aria-label={tr(item.name)}
                    title={collapsed ? tr(item.name) : undefined}
                    aria-current={page === item.name ? "page" : undefined}
                  >
                    <item.icon />
                    <span>{tr(item.name)}</span>
                  </Link>
                </NavigationMenuLink>
              </NavigationMenuItem>
            ))}
          </NavigationMenuList>
        </NavigationMenu>
        <footer className="sidebar-footer">
          <NavigationMenu viewport={false} className="console-nav" aria-label={tr("Settings")}>
            <NavigationMenuList><NavigationMenuItem><NavigationMenuLink asChild>
              <Link to="/settings" aria-label={tr("Settings")} title={collapsed ? tr("Settings") : undefined} aria-current={page === "Settings" ? "page" : undefined}>
                <Settings /><span>{tr("Settings")}</span>
              </Link>
            </NavigationMenuLink></NavigationMenuItem></NavigationMenuList>
          </NavigationMenu>
        </footer>
      </aside>
  );
}
