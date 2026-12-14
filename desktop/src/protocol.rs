#[cfg(any(target_os = "linux", test))]
use serde::Deserialize;
#[cfg(target_os = "linux")]
use serde::Serialize;
#[cfg(any(target_os = "linux", test))]
use std::path::Path;
use std::path::PathBuf;

#[cfg(any(target_os = "linux", test))]
pub const PROTOCOL_VERSION: u32 = 1;
pub const BUILD_VERSION: &str = env!("CARGO_PKG_VERSION");

#[cfg(target_os = "linux")]
#[derive(Clone, Debug, Deserialize, Serialize)]
#[serde(deny_unknown_fields)]
pub struct Request {
    pub protocol_version: u32,
    pub build_version: String,
    pub namespace: String,
    pub background: bool,
    #[serde(default)]
    pub action: String,
}

#[cfg(target_os = "linux")]
#[derive(Debug, Serialize)]
pub struct Reply {
    pub pid: u32,
    pub protocol_version: u32,
    pub build_version: &'static str,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub error: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub state: Option<MasterSnapshot>,
}

#[cfg(target_os = "linux")]
impl Reply {
    pub fn new(error: Option<String>) -> Self {
        Self {
            pid: std::process::id(),
            protocol_version: PROTOCOL_VERSION,
            build_version: BUILD_VERSION,
            error,
            state: None,
        }
    }
}

#[cfg(target_os = "linux")]
#[derive(Debug, Serialize)]
pub struct GatewaySnapshot {
    pub namespace: String,
    pub url: String,
    pub owned: bool,
    pub pid: Option<u32>,
}

#[cfg(target_os = "linux")]
#[derive(Debug, Serialize)]
pub struct WindowSnapshot {
    pub label: String,
    pub visible: bool,
    pub url: String,
}

#[cfg(target_os = "linux")]
#[derive(Debug, Serialize)]
pub struct MasterSnapshot {
    pub gateways: Vec<GatewaySnapshot>,
    pub windows: Vec<WindowSnapshot>,
}

#[cfg(any(target_os = "linux", test))]
#[derive(Debug, Deserialize)]
pub struct BackendReady {
    #[serde(default)]
    pub protocol_version: u32,
    #[serde(default)]
    pub build_version: String,
    #[serde(default)]
    pub session_protocol: u32,
    #[serde(default)]
    pub namespace: String,
    #[serde(default)]
    pub url: String,
    #[serde(default)]
    pub owned: bool,
    pub error: Option<String>,
}

#[cfg(any(target_os = "linux", test))]
impl BackendReady {
    pub fn validate(&self, namespace: &Path) -> Result<tauri::Url, String> {
        if let Some(error) = &self.error {
            return Err(error.clone());
        }
        if self.protocol_version != PROTOCOL_VERSION
            || self.build_version != BUILD_VERSION
            || self.session_protocol != 1
        {
            return Err(
                "Desktop, CLI and gateway builds are incompatible; existing owners were preserved"
                    .into(),
            );
        }
        if Path::new(&self.namespace) != namespace {
            return Err("Gateway namespace changed during startup".into());
        }
        let url = tauri::Url::parse(&self.url).map_err(|e| e.to_string())?;
        if url.scheme() != "http"
            || url.host_str() != Some("127.0.0.1")
            || url.port().is_none()
            || !url.username().is_empty()
            || url.password().is_some()
            || url.path() != "/"
            || url.query().is_some()
            || url.fragment().is_some()
        {
            return Err("Gateway did not return an exact loopback console URL".into());
        }
        Ok(url)
    }
}

pub fn cache_dir() -> Result<PathBuf, String> {
    #[cfg(target_os = "macos")]
    let path = home_dir()?.join("Library/Application Support");
    #[cfg(target_os = "linux")]
    let path = std::env::var_os("XDG_CACHE_HOME")
        .map(PathBuf::from)
        .unwrap_or(home_dir()?.join(".cache"));
    Ok(path)
}

pub fn home_dir() -> Result<PathBuf, String> {
    std::env::var_os("HOME")
        .map(PathBuf::from)
        .filter(|p| p.is_absolute())
        .ok_or_else(|| "An absolute HOME is required".into())
}

pub fn default_namespace() -> Result<PathBuf, String> {
    Ok(cache_dir()?.join("stackharbor"))
}

#[cfg(any(target_os = "linux", test))]
pub fn same_origin(a: &tauri::Url, b: &tauri::Url) -> bool {
    a.origin() == b.origin() && b.username().is_empty() && b.password().is_none()
}
