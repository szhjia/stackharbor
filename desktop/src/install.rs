//! Resumable, per-user integration. The manifest is written before each mutation;
//! removal checks the exact recorded bytes/target before touching an artifact.
use crate::protocol::BUILD_VERSION;
#[path = "agreement_zh.rs"]
mod agreement_zh;
use serde::{Deserialize, Serialize};
use sha2::{Digest, Sha256};
use std::{
    collections::{BTreeMap, HashMap},
    fs,
    io::{Read, Write},
    os::{
        fd::AsRawFd,
        unix::fs::{symlink, MetadataExt, PermissionsExt},
    },
    path::{Path, PathBuf},
    process::{Command, Output, Stdio},
    sync::{Mutex, OnceLock},
    time::{Duration, Instant, SystemTime, UNIX_EPOCH},
};
pub const BUNDLE_ID: &str = "com.xahacktech.stackharbor";
pub const AGENT_LABEL: &str = "com.xahacktech.stackharbor.engine";
const TEAM: &str = "28CG45X4J3";
const PUBLISHER: &str = "Xi'an HengKe InfoTech Co.,Ltd";
const AGREEMENT_VERSION: &str = "2026-11-14";
const PATH_BLOCK: &str = "# >>> StackHarbor managed PATH >>>\ncase \":$PATH:\" in\n  *\":$HOME/.local/bin:\"*) ;;\n  *) export PATH=\"$HOME/.local/bin:$PATH\" ;;\nesac\n# <<< StackHarbor managed PATH <<<\n";
const BASH_LOGIN_PROFILES: [&str; 3] = [".bash_profile", ".bash_login", ".profile"];
const MAX_SHELL_PROFILE_SIZE: u64 = 2 * 1024 * 1024;
const PATH_MARKER: &str = "StackHarbor managed PATH";
const PATH_TARGETS_CHANGED: &str =
    "Shell PATH files changed. Refresh the setup preview before installing.";
static INSTALL_LOCK: Mutex<()> = Mutex::new(());
#[derive(Clone, Serialize)]
pub struct Agreement {
    version: &'static str,
    hash: String,
    text: String,
    text_zh_cn: String,
    publisher: &'static str,
}
#[derive(Clone, Serialize, Deserialize, Default)]
pub struct AgreementState {
    version: String,
    hash: String,
    accepted: bool,
}
#[derive(Serialize)]
pub struct ServiceState {
    enabled: bool,
    status: String,
}
#[derive(Serialize)]
pub struct BackgroundState {
    status: String,
}
#[derive(Clone, Serialize)]
pub struct Conflict {
    path: String,
    reason: String,
}
#[derive(Serialize)]
pub struct SetupStatus {
    complete: bool,
    can_open: bool,
    cli_update_pending: bool,
    upgrade_blocked: bool,
    version: &'static str,
    bundle_id: &'static str,
    installed_path: String,
    cli_path: String,
    skill_path: String,
    path_blocks_written: bool,
    path_targets: Option<PathTargets>,
    path_target_error: Option<String>,
    agreement: AgreementState,
    autostart: ServiceState,
    background: BackgroundState,
    conflicts: Vec<Conflict>,
    issues: Vec<String>,
    #[serde(skip_serializing_if = "Vec::is_empty")]
    restored_paths: Vec<PathBuf>,
}
#[derive(Clone, Debug, Deserialize, PartialEq, Eq, Serialize)]
pub struct PathTargets {
    bash: PathBuf,
    zsh: PathBuf,
}
#[derive(Clone, Default, Serialize, Deserialize)]
struct Artifact {
    path: PathBuf,
    kind: String,
    fingerprint: String,
    #[serde(default)]
    previous_fingerprint: Option<String>,
    #[serde(default)]
    backup: Option<PathBuf>,
    #[serde(default)]
    applied: bool,
    #[serde(default)]
    path_file_created: bool,
    #[serde(default)]
    path_separator_added: bool,
}
#[derive(Default, Serialize, Deserialize)]
struct Manifest {
    #[serde(default)]
    installed_version: String,
    #[serde(default)]
    accepted_at: u64,
    #[serde(default)]
    agreement: AgreementState,
    #[serde(default)]
    artifacts: BTreeMap<String, Artifact>,
    #[serde(default)]
    current: Option<PathBuf>,
    #[serde(default)]
    previous: Option<PathBuf>,
    #[serde(default)]
    complete: bool,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    engine_registration_refresh: Option<PathBuf>,
}
impl Manifest {
    fn agreement_accepted(&self) -> bool {
        self.accepted_at > 0
            && self.agreement.accepted
            && self.agreement.version == AGREEMENT_VERSION
            && self.agreement.hash == agreement().hash
    }

    fn current_installation(&self) -> bool {
        self.complete && self.installed_version == BUILD_VERSION && self.agreement_accepted()
    }
}
#[derive(Clone)]
pub struct Layout {
    pub home: PathBuf,
    pub bundle: PathBuf,
    pub resources: PathBuf,
    pub state: PathBuf,
}
impl Layout {
    pub fn current() -> Result<Self, String> {
        let home = crate::protocol::home_dir()?;
        let executable = std::env::current_exe().map_err(|e| e.to_string())?;
        let bundle = executable
            .parent()
            .and_then(Path::parent)
            .and_then(Path::parent)
            .ok_or("Invalid application bundle")?
            .to_path_buf();
        Ok(Self {
            state: home.join("Library/Application Support").join(BUNDLE_ID),
            resources: bundle.join("Contents/Resources"),
            home,
            bundle,
        })
    }
    pub fn cli(&self) -> PathBuf {
        self.home.join(".local/bin/stackharbor")
    }
    pub fn skill(&self) -> PathBuf {
        self.home.join(".agents/skills/stackharbor")
    }
    pub fn bundled_binary(&self) -> PathBuf {
        self.bundle.join("Contents/MacOS/stackharbor")
    }
    pub fn installed(&self) -> bool {
        let parent = self.bundle.parent();
        (parent == Some(Path::new("/Applications"))
            || parent == Some(self.home.join("Applications").as_path()))
            && self.bundle.extension().is_some_and(|s| s == "app")
            && fs::canonicalize(&self.bundle).ok().as_ref() == Some(&self.bundle)
    }
    fn manifest(&self) -> Result<Manifest, String> {
        if let Ok(st) = fs::symlink_metadata(&self.state) {
            if !st.is_dir()
                || st.uid() != unsafe { libc::geteuid() }
                || st.mode() & 0o777 != 0o700
                || fs::canonicalize(&self.state).map_err(|e| e.to_string())? != self.state
            {
                return Err("Unsafe installation state directory".into());
            }
        }
        let path = self.state.join("install.json");
        match fs::symlink_metadata(&path) {
            Err(e) if e.kind() == std::io::ErrorKind::NotFound => Ok(Manifest::default()),
            Err(e) => Err(e.to_string()),
            Ok(st)
                if st.is_file()
                    && st.uid() == unsafe { libc::geteuid() }
                    && st.mode() & 0o077 == 0 =>
            {
                if st.len() > 2 * 1024 * 1024 {
                    return Err("Oversized install manifest".into());
                }
                serde_json::from_slice(&fs::read(path).map_err(|e| e.to_string())?)
                    .map_err(|e| e.to_string())
            }
            _ => Err("Unsafe installation manifest".into()),
        }
    }
    fn save(&self, manifest: &Manifest) -> Result<(), String> {
        crate::private::directory(&self.state)?;
        atomic_write(
            &self.state.join("install.json"),
            &serde_json::to_vec_pretty(manifest).map_err(|e| e.to_string())?,
            0o600,
        )
    }
}
fn hash(bytes: &[u8]) -> String {
    format!("{:x}", Sha256::digest(bytes))
}
pub fn agreement() -> Agreement {
    let text = format!(
        r#"StackHarbor Desktop — Local Installation Agreement ({AGREEMENT_VERSION})

Publisher: {PUBLISHER} (Developer ID team {TEAM}).

StackHarbor is a local development tool. This installation is for the current macOS user only. It does not install a privileged daemon, collect telemetry, upload project files or send command output to the publisher. Projects may invoke their own network services, containers and commands according to your workspace YAML and explicit actions.

By accepting and selecting Install, you authorize StackHarbor to install the bundled command line program at ~/.local/bin/stackharbor and the complete bundled agent skill at ~/.agents/skills/stackharbor. When ~/.codex or ~/.claude already exists, a compatibility link is added in its skills directory. These integrations are required. Existing unowned entries are preserved unless you explicitly select backed-up migration; backups remain in your local Application Support directory.

The application registers an unprivileged, on-demand background engine through macOS ServiceManagement ({AGENT_LABEL}). The engine starts when a client needs it, and project services start only after your explicit start action. Closing a window, terminal or the application does not stop running projects. Login and reboot do not replay project starts. Use explicit workspace stop/close controls to stop services. macOS may require approval in System Settings > General > Login Items & Extensions.

Open at login is optional and defaults off. It starts the application, not project services. You can change it in Settings. The separate background engine authorization is required for the desktop installation.

Optional shell PATH configuration appends this reversible managed block to ~/.zprofile (zsh) and ~/.bash_profile (bash):

{PATH_BLOCK}
Only this exact block is removed during uninstall; unrelated shell content is preserved. New terminal sessions may be needed.

StackHarbor stores an installation manifest, agreement version/hash/time, backed-up conflicts and verified versioned command line binaries under ~/Library/Application Support/{BUNDLE_ID}. A cached prior client is retained so that running sessions remain manageable after replacing the app. The engine stores local workspace and recovery records. The application does not automatically restart uncertain sessions.

Uninstall integrations requires an idle engine. It unregisters the background agent and optional login item and removes only unchanged artifacts recorded in the manifest. Modified entries remain for you to review. Project YAML, project files and local user history are preserved. Moving the application to Trash does not run an uninstaller.

License: StackHarbor remains distributed under the MIT License. Copyright (c) 2026 StackHarbor contributors. Permission is hereby granted, free of charge, to any person obtaining a copy of this software and associated documentation files (the “Software”), to deal in the Software without restriction, including without limitation the rights to use, copy, modify, merge, publish, distribute, sublicense, and/or sell copies of the Software, and to permit persons to whom the Software is furnished to do so, subject to the following conditions: The above copyright notice and this permission notice shall be included in all copies or substantial portions of the Software. THE SOFTWARE IS PROVIDED “AS IS”, WITHOUT WARRANTY OF ANY KIND, EXPRESS OR IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY, FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM, OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.

The original MIT license and all bundled third-party notices are available in the application’s Resources/licenses directory. This agreement does not reduce your open-source license rights.
"#
    );
    Agreement {
        version: AGREEMENT_VERSION,
        hash: hash(text.as_bytes()),
        text_zh_cn: agreement_zh::text(
            AGREEMENT_VERSION,
            PUBLISHER,
            TEAM,
            AGENT_LABEL,
            BUNDLE_ID,
            PATH_BLOCK,
        ),
        text,
        publisher: PUBLISHER,
    }
}

extern "C" {
    fn stackharbor_service(operation: i32, lock_fd: i32) -> *mut libc::c_char;
}
pub fn service(operation: i32) -> Result<String, String> {
    service_with_lock(operation, None)
}
fn service_with_lock(operation: i32, lock: Option<&fs::File>) -> Result<String, String> {
    #[cfg(debug_assertions)]
    if let Some(status) = crate::native::smoke_service(operation) {
        return Ok(status);
    }
    let lock_fd = lock.map_or(-1, AsRawFd::as_raw_fd);
    let pointer = unsafe { stackharbor_service(operation, lock_fd) };
    if pointer.is_null() {
        return Err("ServiceManagement returned no status".into());
    }
    let bytes = unsafe { std::ffi::CStr::from_ptr(pointer).to_bytes().to_vec() };
    unsafe { libc::free(pointer as *mut _) };
    let value: serde_json::Value = serde_json::from_slice(&bytes).map_err(|e| e.to_string())?;
    if let Some(error) = value["error"].as_str() {
        return Err(error.into());
    }
    Ok(value["status"].as_str().unwrap_or("unknown").into())
}

/// A bounded, timed process invocation used only with native-selected binaries
/// and fixed argument vocabularies. The UI cannot select a command or path.
pub fn command(program: &Path, args: &[&str], timeout: Duration) -> Result<String, String> {
    let output = command_output(program, args, timeout)?;
    if !output.status.success() {
        return Err(String::from_utf8_lossy(&output.stderr).trim().to_string());
    }
    Ok(String::from_utf8_lossy(&output.stdout).into_owned()
        + &String::from_utf8_lossy(&output.stderr))
}

pub(crate) fn command_output(
    program: &Path,
    args: &[&str],
    timeout: Duration,
) -> Result<Output, String> {
    let mut child = Command::new(program)
        .args(args)
        .stdin(Stdio::null())
        .stdout(Stdio::piped())
        .stderr(Stdio::piped())
        .spawn()
        .map_err(|e| e.to_string())?;
    let stdout = child.stdout.take().unwrap();
    let stderr = child.stderr.take().unwrap();
    let out = std::thread::spawn(move || {
        let mut bytes = Vec::new();
        let result = stdout.take(256 * 1024 + 1).read_to_end(&mut bytes);
        (result, bytes)
    });
    let err = std::thread::spawn(move || {
        let mut bytes = Vec::new();
        let result = stderr.take(256 * 1024 + 1).read_to_end(&mut bytes);
        (result, bytes)
    });
    let deadline = Instant::now() + timeout;
    let status = loop {
        match child.try_wait().map_err(|e| e.to_string())? {
            Some(status) => break Ok(status),
            None if Instant::now() >= deadline => {
                let _ = child.kill();
                let _ = child.wait();
                break Err("Native helper deadline exceeded".to_string());
            }
            None => std::thread::sleep(Duration::from_millis(20)),
        }
    };
    let (out_result, out) = out.join().map_err(|_| "Native output reader failed")?;
    let (err_result, err) = err.join().map_err(|_| "Native error reader failed")?;
    out_result.map_err(|e| e.to_string())?;
    err_result.map_err(|e| e.to_string())?;
    if out.len() > 256 * 1024 || err.len() > 256 * 1024 {
        return Err("Native helper output exceeded limit".into());
    }
    Ok(Output {
        status: status?,
        stdout: out,
        stderr: err,
    })
}
fn existing_owned_parent(path: &Path) -> Result<(), String> {
    let mut current = PathBuf::new();
    for component in path.parent().ok_or("Missing parent")?.components() {
        current.push(component);
        match fs::symlink_metadata(&current) {
            Ok(st) if !st.is_dir() || st.file_type().is_symlink() => {
                return Err(format!(
                    "Unsafe integration ancestor: {}",
                    current.display()
                ))
            }
            Err(e) if e.kind() == std::io::ErrorKind::NotFound => break,
            Err(e) => return Err(e.to_string()),
            _ => (),
        }
    }
    Ok(())
}
fn owned_parent(path: &Path) -> Result<(), String> {
    let parent = path.parent().ok_or("Missing parent")?;
    let mut current = PathBuf::new();
    for component in parent.components() {
        current.push(component);
        if let Ok(st) = fs::symlink_metadata(&current) {
            if !st.is_dir() || st.file_type().is_symlink() {
                return Err(format!("Unsafe integration parent: {}", current.display()));
            }
        } else {
            fs::create_dir(&current).map_err(|e| e.to_string())?;
        }
    }
    let st = fs::metadata(parent).map_err(|e| e.to_string())?;
    if st.uid() != unsafe { libc::geteuid() } || st.mode() & 0o022 != 0 {
        return Err("Integration directory is not privately owned".into());
    }
    Ok(())
}
fn atomic_write(path: &Path, bytes: &[u8], mode: u32) -> Result<(), String> {
    write_atomically(path, bytes, mode, |from, to| {
        fs::rename(from, to).map_err(|e| e.to_string())
    })
}
fn write_atomically(
    path: &Path,
    bytes: &[u8],
    mode: u32,
    publish: impl FnOnce(&Path, &Path) -> Result<(), String>,
) -> Result<(), String> {
    owned_parent(path)?;
    if fs::symlink_metadata(path)
        .is_ok_and(|st| !st.is_file() || st.uid() != unsafe { libc::geteuid() })
    {
        return Err(format!("Unsafe file: {}", path.display()));
    }
    let temporary = path.with_file_name(format!(".stackharbor-{}-{}", std::process::id(), now()));
    let mut f = fs::OpenOptions::new()
        .write(true)
        .create_new(true)
        .open(&temporary)
        .map_err(|e| e.to_string())?;
    let result = (|| {
        f.set_permissions(fs::Permissions::from_mode(mode))
            .map_err(|e| e.to_string())?;
        f.write_all(bytes).map_err(|e| e.to_string())?;
        f.sync_all().map_err(|e| e.to_string())?;
        publish(&temporary, path)
    })();
    let _ = fs::remove_file(&temporary);
    result
}
fn now() -> u64 {
    SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .unwrap_or_default()
        .as_millis() as u64
}
fn fingerprint(path: &Path, kind: &str) -> Result<String, String> {
    let st = fs::symlink_metadata(path).map_err(|e| e.to_string())?;
    if st.uid() != unsafe { libc::geteuid() } {
        return Err("Integration belongs to another user".into());
    }
    match kind {
        "link" if st.file_type().is_symlink() => Ok(fs::read_link(path)
            .map_err(|e| e.to_string())?
            .to_string_lossy()
            .into_owned()),
        "tree" if st.is_dir() => tree_hash(path),
        "path" if st.is_file() && st.len() < MAX_SHELL_PROFILE_SIZE => {
            let text = fs::read_to_string(path).map_err(|e| e.to_string())?;
            if text.matches(PATH_BLOCK).count() == 1 {
                Ok(hash(PATH_BLOCK.as_bytes()))
            } else {
                Err("Managed PATH block changed or missing".into())
            }
        }
        _ => Err("Integration type changed".into()),
    }
}
fn tree_hash(path: &Path) -> Result<String, String> {
    fn walk(
        root: &Path,
        path: &Path,
        digest: &mut Sha256,
        count: &mut usize,
    ) -> Result<(), String> {
        let mut entries = fs::read_dir(path)
            .map_err(|e| e.to_string())?
            .collect::<Result<Vec<_>, _>>()
            .map_err(|e| e.to_string())?;
        entries.sort_by_key(|e| e.file_name());
        for entry in entries {
            *count += 1;
            if *count > 4096 {
                return Err("Skill tree exceeds file count limit".into());
            }
            let p = entry.path();
            let st = fs::symlink_metadata(&p).map_err(|e| e.to_string())?;
            if st.file_type().is_symlink() || !(st.is_dir() || st.is_file()) {
                return Err("Skill contains unsupported entries".into());
            }
            digest.update(p.strip_prefix(root).unwrap().to_string_lossy().as_bytes());
            digest.update(if st.is_dir() { b"d" } else { b"f" });
            if st.is_dir() {
                walk(root, &p, digest, count)?;
            } else {
                if st.len() > 8 * 1024 * 1024 {
                    return Err("Skill file exceeds limit".into());
                }
                digest.update(fs::read(p).map_err(|e| e.to_string())?);
            }
        }
        Ok(())
    }
    let mut digest = Sha256::new();
    walk(path, path, &mut digest, &mut 0)?;
    Ok(format!("{:x}", digest.finalize()))
}
fn copy_tree(source: &Path, target: &Path) -> Result<(), String> {
    fs::create_dir(target).map_err(|e| e.to_string())?;
    for entry in fs::read_dir(source).map_err(|e| e.to_string())? {
        let entry = entry.map_err(|e| e.to_string())?;
        let st = entry.file_type().map_err(|e| e.to_string())?;
        if st.is_dir() {
            copy_tree(&entry.path(), &target.join(entry.file_name()))?;
        } else if st.is_file() {
            fs::copy(entry.path(), target.join(entry.file_name())).map_err(|e| e.to_string())?;
        } else {
            return Err("Skill contains unsupported entries".into());
        }
    }
    Ok(())
}
fn matches(artifact: &Artifact) -> bool {
    fingerprint(&artifact.path, &artifact.kind).is_ok_and(|v| v == artifact.fingerprint)
}
fn current_owned(artifact: &Artifact) -> bool {
    fingerprint(&artifact.path, &artifact.kind).is_ok_and(|actual| {
        actual == artifact.fingerprint
            || !artifact.applied && artifact.previous_fingerprint.as_ref() == Some(&actual)
    })
}
fn lock(layout: &Layout) -> Result<fs::File, String> {
    crate::private::directory(&layout.state)?;
    let path = layout.state.join("install.lock");
    if fs::symlink_metadata(&path)
        .is_ok_and(|s| !s.is_file() || s.uid() != unsafe { libc::geteuid() })
    {
        return Err("Unsafe installation lock".into());
    }
    let file = fs::OpenOptions::new()
        .read(true)
        .write(true)
        .create(true)
        .truncate(false)
        .open(path)
        .map_err(|e| e.to_string())?;
    file.set_permissions(fs::Permissions::from_mode(0o600))
        .map_err(|e| e.to_string())?;
    if unsafe { libc::flock(file.as_raw_fd(), libc::LOCK_EX | libc::LOCK_NB) } != 0 {
        return Err("Another installation operation is in progress".into());
    }
    Ok(file)
}

pub fn binary(layout: &Layout) -> Result<PathBuf, String> {
    let manifest = layout.manifest()?;
    let candidate = cached_path(layout, &manifest)?;
    verify_binary(layout, candidate)?;
    Ok(candidate.to_path_buf())
}
fn cached_path<'a>(layout: &Layout, manifest: &'a Manifest) -> Result<&'a Path, String> {
    let candidate = manifest
        .current
        .as_deref()
        .ok_or("Complete desktop setup before starting the engine")?;
    if candidate
        .file_name()
        .is_none_or(|name| name != "stackharbor")
        || candidate.parent().and_then(Path::parent) != Some(&layout.state.join("versions"))
    {
        return Err("Invalid cached CLI path".into());
    }
    Ok(candidate)
}
pub fn refresh_engine_registration(layout: &Layout) -> Result<bool, String> {
    reconcile_engine_registration(layout, false)
}

pub fn status_with_recovery(layout: &Layout) -> Result<SetupStatus, String> {
    let mut recovery = IntegrationRecovery::default();
    if let Err(error) = restore_missing_integrations(layout, &mut recovery) {
        recovery.issues.push(error);
    }
    let registration = reconcile_engine_registration(layout, true);
    let mut result = status(layout)?;
    result.restored_paths = recovery.restored;
    if !result.complete {
        result.issues.extend(recovery.issues);
        if let Err(error) = registration {
            result.issues.push(format!(
                "Could not resume background engine registration: {error}"
            ));
        }
    }
    Ok(result)
}

fn reconcile_engine_registration(layout: &Layout, resume_only: bool) -> Result<bool, String> {
    if !layout.installed()
        || resume_only
            && layout.manifest()?.engine_registration_refresh.as_ref() != Some(&layout.bundle)
    {
        return Ok(false);
    }
    let _guard = INSTALL_LOCK.lock().map_err(|e| e.to_string())?;
    let _lock = lock(layout)?;
    let mut manifest = layout.manifest()?;
    if !manifest.current_installation() {
        return Ok(false);
    }
    let pending = manifest.engine_registration_refresh.as_ref() == Some(&layout.bundle);
    if !pending && (resume_only || manifest.engine_registration_refresh.is_some()) {
        return Ok(false);
    }
    repair_engine_registration(
        pending,
        resume_only,
        &mut MacEngineRegistration {
            layout,
            manifest: &mut manifest,
        },
    )
}

trait EngineRegistration {
    type Lock;
    fn status(&mut self) -> Result<String, String>;
    fn idle_lock(&mut self) -> Result<Option<(Self::Lock, bool)>, String>;
    fn set_pending(&mut self, pending: bool) -> Result<(), String>;
    fn unregister(&mut self, lock: &Self::Lock) -> Result<String, String>;
    fn refresh_bundle(&mut self) -> Result<(), String>;
    fn register(&mut self) -> Result<String, String>;
}

fn repair_engine_registration(
    pending: bool,
    resume_only: bool,
    ops: &mut impl EngineRegistration,
) -> Result<bool, String> {
    let eligible = |status: &str| match status {
        "enabled" => !resume_only,
        "not_registered" => pending,
        _ => false,
    };
    let status = ops.status()?;
    if !eligible(&status) {
        if pending && status == "requires_approval" {
            ops.set_pending(false)?;
        }
        return Ok(false);
    }
    let Some((idle_lock, job_absent)) = ops.idle_lock()? else {
        return Ok(false);
    };
    // A timed-out unregister may have completed between the status read and
    // acquiring its lease. Use the current status under that lease.
    let status = ops.status()?;
    if !eligible(&status) {
        if pending && status == "requires_approval" {
            ops.set_pending(false)?;
        }
        return Ok(false);
    }
    if status == "enabled" {
        ops.set_pending(true)?;
        if ops.unregister(&idle_lock)? != "unregistered_for_refresh" {
            // No removal was started. Keep a user-side change to the service.
            ops.set_pending(false)?;
            return Ok(false);
        }
    } else if !job_absent {
        // On recovery we no longer have a completion callback. Verify that
        // launchd has finished removing the old job before re-registering.
        return Ok(false);
    }
    if ops.status()? == "requires_approval" {
        ops.set_pending(false)?;
        return Ok(false);
    }
    // Refresh the bundle after unregister completes. Otherwise ServiceManagement
    // can resubmit the previous bundle's executable signing constraint.
    ops.refresh_bundle()?;
    let status = ops.status()?;
    let status = if status == "not_registered" {
        ops.register()?
    } else {
        status
    };
    match status.as_str() {
        "enabled" | "requires_approval" => ops.set_pending(false)?,
        _ => {
            return Err(format!(
                "Could not restore the background service ({status})"
            ))
        }
    }
    Ok(status == "enabled")
}

const LAUNCH_SERVICES_REGISTRAR: &str = "/System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/Support/lsregister";

struct MacEngineRegistration<'a> {
    layout: &'a Layout,
    manifest: &'a mut Manifest,
}

impl EngineRegistration for MacEngineRegistration<'_> {
    type Lock = fs::File;

    fn status(&mut self) -> Result<String, String> {
        service(0)
    }

    fn idle_lock(&mut self) -> Result<Option<(fs::File, bool)>, String> {
        verify_binary(self.layout, &self.layout.bundled_binary())?;
        if !Path::new(LAUNCH_SERVICES_REGISTRAR).is_file() || self.layout.bundle.to_str().is_none()
        {
            return Err("Cannot refresh Launch Services for the installed bundle".into());
        }
        crate::engine::Engine::idle_registration_lock(&self.layout.home)
    }

    fn set_pending(&mut self, pending: bool) -> Result<(), String> {
        self.manifest.engine_registration_refresh = pending.then(|| self.layout.bundle.clone());
        self.layout.save(self.manifest)
    }

    fn unregister(&mut self, lock: &fs::File) -> Result<String, String> {
        service_with_lock(3, Some(lock))
    }

    fn refresh_bundle(&mut self) -> Result<(), String> {
        let bundle = self
            .layout
            .bundle
            .to_str()
            .ok_or("Invalid application path")?;
        command(
            Path::new(LAUNCH_SERVICES_REGISTRAR),
            &["-f", bundle],
            Duration::from_secs(5),
        )?;
        Ok(())
    }

    fn register(&mut self) -> Result<String, String> {
        service(4)
    }
}
fn verify_binary(layout: &Layout, path: &Path) -> Result<(), String> {
    type Identity = (u64, u64, u64, i64, i64, i64, i64);
    static VERIFIED: OnceLock<Mutex<HashMap<PathBuf, Identity>>> = OnceLock::new();
    let mut verified = VERIFIED
        .get_or_init(|| Mutex::new(HashMap::new()))
        .lock()
        .map_err(|e| e.to_string())?;
    let st = fs::symlink_metadata(path).map_err(|e| e.to_string())?;
    if !st.is_file()
        || st.mode() & 0o022 != 0
        || fs::canonicalize(path).map_err(|e| e.to_string())? != path
    {
        return Err("Unsafe cached CLI".into());
    }
    let identity = (
        st.dev(),
        st.ino(),
        st.len(),
        st.mtime(),
        st.mtime_nsec(),
        st.ctime(),
        st.ctime_nsec(),
    );
    if verified.get(path) == Some(&identity) {
        return Ok(());
    }
    command(
        Path::new("/usr/bin/codesign"),
        &[
            "--verify",
            "--strict",
            path.to_str().ok_or("Invalid CLI path")?,
        ],
        Duration::from_secs(10),
    )?;
    let signature = command(
        Path::new("/usr/bin/codesign"),
        &["-d", "--verbose=4", path.to_str().unwrap()],
        Duration::from_secs(10),
    )?;
    let metadata = fs::read(layout.resources.join("build.json"))
        .ok()
        .and_then(|b| serde_json::from_slice::<serde_json::Value>(&b).ok());
    let internal = cfg!(debug_assertions)
        || metadata.as_ref().and_then(|v| v["distribution"].as_str()) == Some("internal");
    if !(signature.contains(&format!("TeamIdentifier={TEAM}"))
        || internal && signature.contains("Signature=adhoc"))
    {
        return Err(
            "CLI publisher signature does not match the application's Developer ID team".into(),
        );
    }
    // A version directory carries the immutable content digest, not just a name.
    if path.starts_with(layout.state.join("versions")) {
        let bytes = fs::read(path).map_err(|e| e.to_string())?;
        let suffix = format!("-{}", hash(&bytes));
        if path
            .parent()
            .and_then(Path::file_name)
            .is_none_or(|s| !s.to_string_lossy().ends_with(&suffix))
        {
            return Err("Cached CLI content hash does not match its version".into());
        }
    }
    if verified.len() >= 32 {
        verified.clear();
    }
    verified.insert(path.to_path_buf(), identity);
    Ok(())
}
fn prepare_cache(layout: &Layout, manifest: &Manifest) -> Result<PathBuf, String> {
    let source = layout.bundled_binary();
    verify_binary(layout, &source)?;
    let bytes = fs::read(&source).map_err(|e| e.to_string())?;
    let destination = cache_destination(layout, &bytes);
    let incompatible = crate::engine::Engine::existing()?
        .is_some_and(|endpoint| endpoint.build_version != BUILD_VERSION);
    if incompatible
        || manifest
            .current
            .as_ref()
            .is_some_and(|current| current != &destination)
    {
        crate::engine::Engine::idle_shutdown()?;
    }
    if !destination.exists() {
        atomic_write(&destination, &bytes, 0o755)?;
    }
    verify_binary(layout, &destination)?;
    // Cache GC is intentionally conservative: all former clients remain usable
    // for live engine recovery until an explicit idle uninstall.
    Ok(destination)
}
fn cache_destination(layout: &Layout, bytes: &[u8]) -> PathBuf {
    layout
        .state
        .join("versions")
        .join(format!("{BUILD_VERSION}-{}", hash(bytes)))
        .join("stackharbor")
}
fn compatibility(layout: &Layout) -> Vec<(String, PathBuf)> {
    [".codex", ".claude"]
        .into_iter()
        .filter(|name| layout.home.join(name).is_dir())
        .map(|name| {
            (
                name.into(),
                layout.home.join(name).join("skills/stackharbor"),
            )
        })
        .collect()
}
fn bash_login_profile(layout: &Layout) -> Result<&'static str, String> {
    let mut unused = None;
    for name in BASH_LOGIN_PROFILES {
        let path = layout.home.join(name);
        match fs::symlink_metadata(&path) {
            // A dangling link is ignored by Bash but still occupies its name.
            Ok(st)
                if st.is_symlink()
                    && fs::metadata(&path)
                        .is_err_and(|error| error.kind() == std::io::ErrorKind::NotFound) => {}
            Ok(_) => return Ok(name),
            Err(e) if e.kind() == std::io::ErrorKind::NotFound => {
                unused.get_or_insert(name);
            }
            Err(e) => {
                return Err(format!(
                    "Cannot inspect shell profile {}: {e}",
                    path.display()
                ))
            }
        }
    }
    unused.ok_or_else(|| "No safe Bash login profile is available for PATH setup.".into())
}
fn shell_profile_metadata(path: &Path) -> Result<Option<fs::Metadata>, String> {
    match fs::symlink_metadata(path) {
        Ok(st)
            if st.is_file()
                && st.uid() == unsafe { libc::geteuid() }
                && st.len() < MAX_SHELL_PROFILE_SIZE =>
        {
            Ok(Some(st))
        }
        Ok(_) => Err(format!("Unsafe shell profile: {}", path.display())),
        Err(e) if e.kind() == std::io::ErrorKind::NotFound => Ok(None),
        Err(e) => Err(format!(
            "Cannot inspect shell profile: {}: {e}",
            path.display()
        )),
    }
}
fn path_targets(layout: &Layout, bash: &str) -> Result<PathTargets, String> {
    let targets = PathTargets {
        bash: layout.home.join(bash),
        zsh: layout.home.join(".zprofile"),
    };
    for path in [&targets.zsh, &targets.bash] {
        shell_profile_metadata(path)?;
    }
    Ok(targets)
}
fn inactive_bash_artifact(key: &str, artifact: &Artifact, active: &str) -> bool {
    artifact.kind == "path" && key != active && BASH_LOGIN_PROFILES.contains(&key)
}
fn prune_retired_bash_entries(manifest: &mut Manifest, active: &str) {
    manifest.artifacts.retain(|key, artifact| {
        if !inactive_bash_artifact(key, artifact, active) {
            return true;
        }
        match shell_profile_metadata(&artifact.path) {
            Ok(None) => false,
            Ok(Some(_)) => {
                fs::read_to_string(&artifact.path).map_or(true, |text| text.contains(PATH_MARKER))
            }
            Err(_) => true,
        }
    });
}
fn desired(
    layout: &Layout,
    cached: &Path,
    targets: Option<&PathTargets>,
) -> Result<Vec<(String, Artifact)>, String> {
    let skill_hash = tree_hash(&layout.resources.join("skill"))?;
    let mut items = vec![
        (
            "cli".into(),
            Artifact {
                path: layout.cli(),
                kind: "link".into(),
                fingerprint: cached.to_string_lossy().into_owned(),
                ..Default::default()
            },
        ),
        (
            "skill".into(),
            Artifact {
                path: layout.skill(),
                kind: "tree".into(),
                fingerprint: skill_hash,
                ..Default::default()
            },
        ),
    ];
    for (name, path) in compatibility(layout) {
        items.push((
            name,
            Artifact {
                path,
                kind: "link".into(),
                fingerprint: layout.skill().to_string_lossy().into_owned(),
                ..Default::default()
            },
        ));
    }
    if let Some(targets) = targets {
        for path in [&targets.zsh, &targets.bash] {
            let name = path
                .file_name()
                .and_then(|name| name.to_str())
                .ok_or("Invalid shell profile path")?;
            items.push((
                name.into(),
                Artifact {
                    path: path.clone(),
                    kind: "path".into(),
                    fingerprint: hash(PATH_BLOCK.as_bytes()),
                    ..Default::default()
                },
            ));
        }
    }
    Ok(items)
}
fn required_integrations(layout: &Layout) -> impl Iterator<Item = (String, PathBuf)> {
    [
        ("cli".into(), layout.cli()),
        ("skill".into(), layout.skill()),
    ]
    .into_iter()
    .chain(compatibility(layout))
}

fn versioned_cli_path(layout: &Layout, path: &Path) -> bool {
    path.file_name().is_some_and(|name| name == "stackharbor")
        && path.parent().is_some_and(|directory| {
            directory.parent() == Some(layout.state.join("versions").as_path())
                && directory
                    .file_name()
                    .and_then(|name| name.to_str())
                    .and_then(|name| name.rsplit_once('-'))
                    .is_some_and(|(version, digest)| {
                        !version.is_empty()
                            && digest.len() == 64
                            && digest.bytes().all(|byte| byte.is_ascii_hexdigit())
                    })
        })
}

fn repairable_cli_target(layout: &Layout, manifest: &Manifest, path: &Path) -> Option<PathBuf> {
    let recorded = manifest.artifacts.get("cli")?;
    if path != layout.cli()
        || recorded.path != path
        || recorded.kind != "link"
        || !versioned_cli_path(layout, Path::new(&recorded.fingerprint))
        || existing_owned_parent(path).is_err()
    {
        return None;
    }
    let target = PathBuf::from(fingerprint(path, "link").ok()?);
    if !versioned_cli_path(layout, &target)
        || ![target.as_path(), target.parent()?]
            .into_iter()
            .all(|entry| {
                fs::symlink_metadata(entry).is_ok_and(|st| {
                    st.uid() == unsafe { libc::geteuid() } && st.mode() & 0o022 == 0
                })
            })
        || verify_binary(layout, &target).is_err()
    {
        return None;
    }
    // This is evidence for safely backing up the link. Setup always installs
    // the verified bundled CLI and never adopts the old link's target.
    Some(target)
}

fn compatible_skill_paths(layout: &Layout, manifest: &Manifest) -> Vec<PathBuf> {
    let skill = layout.skill();
    if existing_owned_parent(&skill).is_err()
        || !fs::symlink_metadata(&skill).is_ok_and(|st| st.uid() == unsafe { libc::geteuid() })
    {
        return Vec::new();
    }
    let Ok(root) = fs::canonicalize(&skill) else {
        return Vec::new();
    };
    let managed = manifest.artifacts.get("skill").is_some_and(|artifact| {
        artifact.path == skill && artifact.kind == "tree" && current_owned(artifact)
    });
    if !managed
        && (!root.is_dir()
            || !tree_hash(&layout.resources.join("skill"))
                .is_ok_and(|expected| tree_hash(&root).is_ok_and(|actual| actual == expected)))
    {
        return Vec::new();
    }
    let mut paths = vec![skill];
    paths.extend(compatibility(layout).into_iter().filter_map(|(_, path)| {
        (existing_owned_parent(&path).is_ok()
            && fingerprint(&path, "link").is_ok()
            && fs::canonicalize(&path).is_ok_and(|target| target == root))
        .then_some(path)
    }));
    paths
}
fn conflicts(layout: &Layout, manifest: &Manifest, compatible_skills: &[PathBuf]) -> Vec<Conflict> {
    let mut found = Vec::new();
    for (key, path) in required_integrations(layout) {
        if fs::symlink_metadata(&path).is_ok()
            && !compatible_skills.contains(&path)
            && !manifest
                .artifacts
                .get(&key)
                .is_some_and(|artifact| artifact.path == path && current_owned(artifact))
            && (key != "cli" || repairable_cli_target(layout, manifest, &path).is_none())
        {
            found.push(Conflict { path: path.to_string_lossy().into_owned(), reason: "Existing entry is unowned or has been modified; explicit backed-up migration is required".into() });
        }
    }
    found
}
fn path_missing(path: &Path) -> bool {
    fs::symlink_metadata(path).is_err_and(|e| e.kind() == std::io::ErrorKind::NotFound)
}
#[derive(Default)]
struct IntegrationRecovery {
    restored: Vec<PathBuf>,
    issues: Vec<String>,
}
impl IntegrationRecovery {
    fn record(&mut self, path: &Path, result: Result<(), String>) {
        match result {
            Ok(()) => self.restored.push(path.to_path_buf()),
            Err(error) => self.issues.push(format!(
                "Could not restore integration at {}: {error}",
                path.display()
            )),
        }
    }
}
fn restore_missing_integrations(
    layout: &Layout,
    recovery: &mut IntegrationRecovery,
) -> Result<(), String> {
    if !layout.installed() {
        return Ok(());
    }
    let observed = layout.manifest()?;
    if !observed.current_installation()
        || !(observed.current.as_deref().is_some_and(path_missing)
            || observed
                .artifacts
                .values()
                .any(|a| a.applied && path_missing(&a.path)))
    {
        return Ok(());
    }
    let _guard = INSTALL_LOCK.lock().map_err(|e| e.to_string())?;
    let _lock = lock(layout)?;
    let manifest = layout.manifest()?;
    if !manifest.current_installation() {
        return Ok(());
    }
    let cached = cached_path(layout, &manifest)?;
    if path_missing(cached) {
        let restore_cache = || {
            let bundled = layout.bundled_binary();
            verify_binary(layout, &bundled)?;
            let bytes = fs::read(bundled).map_err(|e| e.to_string())?;
            if cache_destination(layout, &bytes) != cached {
                return Err(
                    "The bundled CLI differs from the recorded cache. Run repair to update it."
                        .into(),
                );
            }
            write_atomically(cached, &bytes, 0o755, rename_exclusive)?;
            verify_binary(layout, cached)
        };
        recovery.record(cached, restore_cache());
    }
    let targets = bash_login_profile(layout)
        .and_then(|bash| path_targets(layout, bash))
        .ok();
    for (key, artifact) in desired(layout, cached, targets.as_ref())? {
        let Some(recorded) = manifest.artifacts.get(&key) else {
            continue;
        };
        if !recorded.applied
            || recorded.path != artifact.path
            || recorded.kind != artifact.kind
            || recorded.fingerprint != artifact.fingerprint
            || !path_missing(&artifact.path)
        {
            continue;
        }
        if artifact.kind == "path"
            && (!recorded.path_file_created
                || (key != ".zprofile" && bash_login_profile(layout).ok() != Some(key.as_str())))
        {
            continue;
        }
        if key == "cli" && verify_binary(layout, cached).is_err() {
            continue;
        }
        if matches!(key.as_str(), ".codex" | ".claude")
            && !compatible_skill_paths(layout, &manifest).contains(&layout.skill())
        {
            continue;
        }
        let result =
            create_integration(layout, &artifact).and_then(|()| verify_artifact(&artifact));
        recovery.record(&artifact.path, result);
    }
    Ok(())
}
pub fn status(layout: &Layout) -> Result<SetupStatus, String> {
    let manifest = layout.manifest()?;
    let accepted = manifest.agreement_accepted();
    let background = service(0).unwrap_or_else(|e| format!("error: {e}"));
    let autostart = service(10).unwrap_or_else(|e| format!("error: {e}"));
    let compatible_skills = compatible_skill_paths(layout, &manifest);
    let found = conflicts(layout, &manifest, &compatible_skills);
    let unverified: Vec<_> = required_integrations(layout)
        .filter(|(key, path)| {
            !compatible_skills.contains(path)
                && !manifest
                    .artifacts
                    .get(key)
                    .is_some_and(|artifact| &artifact.path == path && matches(artifact))
        })
        .collect();
    let bash = bash_login_profile(layout);
    let path_blocks_written = bash.as_ref().is_ok_and(|bash_profile| {
        [".zprofile", *bash_profile]
            .iter()
            .all(|name| manifest.artifacts.get(*name).is_some_and(matches))
    });
    let (path_targets, path_target_error) = match &bash {
        Ok(name) => match path_targets(layout, name) {
            Ok(targets) => (Some(targets), None),
            Err(error) => (None, Some(error)),
        },
        Err(error) => (None, Some(error.clone())),
    };
    let mut issues = Vec::new();
    if !layout.installed() {
        issues.push("Move StackHarbor.app to /Applications or ~/Applications and reopen it before installation. Mounted DMG and temporary copies cannot install integrations.".into());
    }
    if background != "enabled" {
        issues.push(format!("Background engine status: {background}. Review System Settings > General > Login Items & Extensions."));
    }
    let cached = cached_path(layout, &manifest).and_then(|current| {
        if path_missing(current) {
            return Err(integration_issue(current));
        }
        verify_binary(layout, current)?;
        Ok(current)
    });
    if let Err(error) = &cached {
        issues.push(if manifest.current.is_none() {
            "Required cached command line program is not installed".into()
        } else {
            error.clone()
        });
    }
    let cli_binary_changed = cached.as_ref().is_ok_and(|current| {
        fs::read(layout.bundled_binary())
            .is_ok_and(|bytes| cache_destination(layout, &bytes) != **current)
    });
    let cli_link_needs_repair = unverified.iter().any(|(key, path)| {
        key == "cli" && repairable_cli_target(layout, &manifest, path).is_some()
    });
    let cli_update_pending = cli_binary_changed || cli_link_needs_repair;
    let upgrade_blocked = if cli_binary_changed {
        match crate::engine::Engine::existing().and_then(|engine| {
            engine
                .as_ref()
                .map_or(Ok(false), crate::engine::Engine::has_active_work)
        }) {
            Ok(active) => active,
            Err(error) => {
                issues.push(error);
                false
            }
        }
    } else {
        false
    };
    for (key, path) in &unverified {
        if key == "cli" && cli_link_needs_repair {
            continue;
        }
        if (manifest.complete || manifest.artifacts.contains_key(key))
            && !found
                .iter()
                .any(|conflict| Path::new(&conflict.path) == path)
        {
            issues.push(integration_issue(path));
        }
    }
    for (key, artifact) in &manifest.artifacts {
        if artifact.kind == "path"
            && !bash
                .as_ref()
                .is_ok_and(|active| inactive_bash_artifact(key, artifact, active))
            && !matches(artifact)
        {
            issues.push(integration_issue(&artifact.path));
        }
    }
    Ok(SetupStatus {
        complete: manifest.complete
            && manifest.installed_version == BUILD_VERSION
            && accepted
            && !cli_update_pending
            && unverified.is_empty()
            && found.is_empty()
            && issues.is_empty(),
        can_open: layout.installed()
            && accepted
            && !manifest.installed_version.is_empty()
            && background == "enabled"
            && cached.is_ok(),
        cli_update_pending,
        upgrade_blocked,
        version: BUILD_VERSION,
        bundle_id: BUNDLE_ID,
        installed_path: layout.bundle.to_string_lossy().into_owned(),
        cli_path: layout.cli().to_string_lossy().into_owned(),
        skill_path: layout.skill().to_string_lossy().into_owned(),
        path_blocks_written,
        path_targets,
        path_target_error,
        agreement: AgreementState {
            accepted,
            ..manifest.agreement
        },
        autostart: ServiceState {
            enabled: autostart == "enabled",
            status: autostart,
        },
        background: BackgroundState { status: background },
        conflicts: found,
        issues,
        restored_paths: Vec::new(),
    })
}
fn integration_issue(path: &Path) -> String {
    if path_missing(path) {
        format!("Missing integration: {}", path.display())
    } else {
        format!("Integration did not verify: {}", path.display())
    }
}
fn rename_exclusive(from: &Path, to: &Path) -> Result<(), String> {
    use std::os::unix::ffi::OsStrExt;
    let from = std::ffi::CString::new(from.as_os_str().as_bytes()).map_err(|e| e.to_string())?;
    let to = std::ffi::CString::new(to.as_os_str().as_bytes()).map_err(|e| e.to_string())?;
    if unsafe { libc::renamex_np(from.as_ptr(), to.as_ptr(), libc::RENAME_EXCL) } == 0 {
        Ok(())
    } else {
        Err(std::io::Error::last_os_error().to_string())
    }
}
fn create_integration(layout: &Layout, artifact: &Artifact) -> Result<(), String> {
    owned_parent(&artifact.path)?;
    match artifact.kind.as_str() {
        "link" => {
            symlink(Path::new(&artifact.fingerprint), &artifact.path).map_err(|e| e.to_string())
        }
        "path" => write_atomically(
            &artifact.path,
            PATH_BLOCK.as_bytes(),
            0o600,
            rename_exclusive,
        ),
        "tree" => {
            let staging = layout.state.join(format!("skill-staging-{}", now()));
            fs::create_dir(&staging).map_err(|e| e.to_string())?;
            let staged = staging.join("skill");
            let result = (|| {
                copy_tree(&layout.resources.join("skill"), &staged)?;
                if tree_hash(&staged)? != artifact.fingerprint {
                    return Err("Bundled skill changed during installation".into());
                }
                rename_exclusive(&staged, &artifact.path)
            })();
            let _ = fs::remove_dir_all(staging);
            result
        }
        _ => Err("Unknown owned artifact type".into()),
    }
}
fn verify_artifact(artifact: &Artifact) -> Result<(), String> {
    if matches(artifact) {
        Ok(())
    } else {
        Err(format!(
            "Integration did not verify: {}",
            artifact.path.display()
        ))
    }
}
fn stage_artifact(
    layout: &Layout,
    manifest: &mut Manifest,
    key: &str,
    mut artifact: Artifact,
    migrate: bool,
) -> Result<(), String> {
    owned_parent(&artifact.path)?;
    if let Some(previous) = manifest.artifacts.get(key) {
        artifact.backup = previous.backup.clone();
        if matches(previous)
            && previous.kind == artifact.kind
            && previous.fingerprint == artifact.fingerprint
        {
            artifact.applied = true;
            artifact.path_file_created = previous.path_file_created;
            artifact.path_separator_added = previous.path_separator_added;
            manifest.artifacts.insert(key.into(), artifact);
            layout.save(manifest)?;
            return Ok(());
        }
    }
    // PATH files are shared files: preserve all user text outside our exact block.
    if artifact.kind == "path" {
        let st = shell_profile_metadata(&artifact.path)?;
        let text = if st.is_some() {
            fs::read_to_string(&artifact.path).map_err(|e| e.to_string())?
        } else {
            String::new()
        };
        let owned = manifest.artifacts.get(key).is_some_and(matches);
        if text.contains(PATH_MARKER) && !owned && !migrate {
            return Err("Existing PATH block requires explicit backed-up migration".into());
        }
        if text.contains(PATH_MARKER) && text.matches(PATH_BLOCK).count() != 1 {
            return Err("Shell profile has a modified or duplicate PATH block; preserve it and repair the block manually".into());
        }
        if !owned && text.contains(PATH_BLOCK) {
            let backup = layout
                .state
                .join("backups")
                .join(format!("{}-{}", now(), key));
            atomic_write(&backup, text.as_bytes(), 0o600)?;
            artifact.backup = Some(backup);
        }
        let append_block = !text.contains(PATH_BLOCK);
        artifact.path_file_created = st.is_none();
        artifact.path_separator_added = append_block && !text.is_empty() && !text.ends_with('\n');
        manifest.artifacts.insert(key.into(), artifact.clone());
        manifest.complete = false;
        layout.save(manifest)?;
        if append_block {
            let separator = if artifact.path_separator_added {
                "\n"
            } else {
                ""
            };
            let next = format!("{text}{separator}{PATH_BLOCK}");
            atomic_write(
                &artifact.path,
                next.as_bytes(),
                st.map_or(0o600, |s| s.mode() & 0o777),
            )?;
        }
    } else {
        let previous = manifest
            .artifacts
            .get(key)
            .filter(|p| p.path == artifact.path && p.kind == artifact.kind && current_owned(p))
            .cloned();
        artifact.previous_fingerprint = previous
            .as_ref()
            .and_then(|p| fingerprint(&p.path, &p.kind).ok());
        let exists = fs::symlink_metadata(&artifact.path).is_ok();
        let repair_target = if exists && previous.is_none() && key == "cli" {
            repairable_cli_target(layout, manifest, &artifact.path)
        } else {
            None
        };
        if exists && previous.is_none() && !migrate && repair_target.is_none() {
            return Err(format!(
                "Unowned integration was preserved: {}",
                artifact.path.display()
            ));
        }
        if exists && previous.is_none() {
            let backup = layout
                .state
                .join("backups")
                .join(format!("{}-{}", now(), key));
            owned_parent(&backup)?;
            artifact.backup = Some(backup);
        }
        manifest.artifacts.insert(key.into(), artifact.clone());
        manifest.complete = false;
        layout.save(manifest)?;
        if exists {
            if previous.is_some() {
                if !previous.as_ref().is_some_and(current_owned) {
                    return Err("Integration changed during installation".into());
                }
                if artifact.kind == "tree" {
                    let backup =
                        layout
                            .state
                            .join("backups")
                            .join(format!("{}-owned-{}", now(), key));
                    owned_parent(&backup)?;
                    rename_exclusive(&artifact.path, &backup)?;
                } else {
                    fs::remove_file(&artifact.path).map_err(|e| e.to_string())?;
                }
            } else {
                if repair_target.as_ref().is_some_and(|target| {
                    fingerprint(&artifact.path, "link").ok().as_deref() != target.to_str()
                }) {
                    return Err("Integration changed during installation".into());
                }
                rename_exclusive(&artifact.path, artifact.backup.as_ref().unwrap())?;
            }
        }
        create_integration(layout, &artifact)?;
    }
    verify_artifact(&artifact)?;
    artifact.applied = true;
    artifact.previous_fingerprint = None;
    manifest.artifacts.insert(key.into(), artifact);
    layout.save(manifest)
}
pub fn setup(
    layout: &Layout,
    accept: bool,
    agreement_hash: &str,
    auto_start: bool,
    migrate: bool,
    previewed_targets: Option<PathTargets>,
) -> Result<SetupStatus, String> {
    let _guard = INSTALL_LOCK.lock().map_err(|e| e.to_string())?;
    if !layout.installed() {
        return Err("Move StackHarbor.app to /Applications or ~/Applications and reopen it before installation; DMG and temporary copies are refused".into());
    }
    let agreement = agreement();
    if !accept || agreement_hash != agreement.hash {
        return Err(
            "Accept the current complete installation agreement before installing integrations"
                .into(),
        );
    }
    let bash = if let Some(expected) = &previewed_targets {
        let name = bash_login_profile(layout)?;
        if path_targets(layout, name)? != *expected {
            return Err(PATH_TARGETS_CHANGED.into());
        }
        Some(name)
    } else {
        None
    };
    let _lock = lock(layout)?;
    let mut manifest = layout.manifest()?;
    let compatible_skills = compatible_skill_paths(layout, &manifest);
    if !migrate && !conflicts(layout, &manifest, &compatible_skills).is_empty() {
        return status(layout);
    }
    let cached = match prepare_cache(layout, &manifest) {
        Ok(cached) => cached,
        Err(error) => {
            let mut status = status(layout)?;
            status.complete = false;
            if error != crate::engine::Engine::BUSY_SHUTDOWN || !status.upgrade_blocked {
                status.issues.push(error);
            }
            return Ok(status);
        }
    };
    let desired = desired(layout, &cached, previewed_targets.as_ref())?;
    manifest.agreement = AgreementState {
        version: AGREEMENT_VERSION.into(),
        hash: agreement.hash,
        accepted: true,
    };
    manifest.accepted_at = now();
    manifest.complete = false;
    manifest.engine_registration_refresh = None;
    if manifest.current.as_ref() != Some(&cached) {
        manifest.previous = manifest.current.replace(cached);
    }
    layout.save(&manifest)?;
    let result = (|| {
        for (key, artifact) in desired {
            if bash == Some(key.as_str()) && bash_login_profile(layout)? != key {
                return Err(PATH_TARGETS_CHANGED.into());
            }
            // Verification of an equivalent skill leaves its ownership with the user.
            if compatible_skills.contains(&artifact.path)
                && !manifest.artifacts.get(&key).is_some_and(|recorded| {
                    recorded.path == artifact.path && current_owned(recorded)
                })
            {
                continue;
            }
            stage_artifact(layout, &mut manifest, &key, artifact, migrate)?;
        }
        if let Some(active) = bash {
            prune_retired_bash_entries(&mut manifest, active);
        }
        let background = service(1)?;
        if background != "enabled" {
            return Err(format!("Background service requires macOS authorization ({background}); approve it in Login Items & Extensions, then resume setup"));
        }
        let autostart = service(if auto_start { 11 } else { 12 })?;
        if auto_start && autostart != "enabled" {
            return Err(format!(
                "Login startup authorization is pending ({autostart})"
            ));
        }
        manifest.installed_version = BUILD_VERSION.into();
        manifest.complete = true;
        layout.save(&manifest)
    })();
    let mut status = status(layout)?;
    if let Err(error) = result {
        status.complete = false;
        status.issues.push(error);
    }
    Ok(status)
}
pub fn set_autostart(layout: &Layout, enabled: bool) -> Result<SetupStatus, String> {
    let _guard = INSTALL_LOCK.lock().map_err(|e| e.to_string())?;
    let manifest = layout.manifest()?;
    if !manifest.agreement_accepted() {
        return Err("Complete the current installation agreement first".into());
    }
    let _lock = lock(layout)?;
    service(if enabled { 11 } else { 12 })?;
    status(layout)
}
fn remove_path_block(artifact: &Artifact) -> Result<(), String> {
    let path = &artifact.path;
    let text = fs::read_to_string(path).map_err(|e| e.to_string())?;
    let (before, after) = text
        .split_once(PATH_BLOCK)
        .ok_or("Managed PATH block missing")?;
    if artifact.path_file_created && before.is_empty() && after.is_empty() {
        return fs::remove_file(path).map_err(|e| e.to_string());
    }
    let before = if artifact.path_separator_added && after.is_empty() {
        before.strip_suffix('\n').unwrap_or(before)
    } else {
        before
    };
    let mode = fs::metadata(path).map_err(|e| e.to_string())?.mode() & 0o777;
    atomic_write(path, format!("{before}{after}").as_bytes(), mode)
}
pub fn uninstall(
    layout: &Layout,
    engine: &crate::engine::Engine,
    namespace: &str,
) -> Result<SetupStatus, String> {
    let _guard = INSTALL_LOCK.lock().map_err(|e| e.to_string())?;
    let mut manifest = layout.manifest()?;
    if !manifest.agreement_accepted() {
        return Err(
            "Accept the current installation agreement before uninstalling integrations".into(),
        );
    }
    // Validate every ancestor before any engine or filesystem mutation. A user
    // may have moved an owned tree and replaced its parent with a symlink.
    for artifact in manifest.artifacts.values() {
        existing_owned_parent(&artifact.path)?;
    }
    let _lock = lock(layout)?;
    // The engine is the authority for idleness. Never signal its PID or any
    // workspace process; a refused idle shutdown makes uninstall a no-op.
    let _ = (engine, namespace);
    crate::engine::Engine::idle_shutdown()?;
    if manifest.engine_registration_refresh.take().is_some() {
        layout.save(&manifest)?;
    }
    service(2)?;
    service(12)?;
    let mut issues = Vec::new();
    for (key, artifact) in manifest.artifacts.clone().into_iter().rev() {
        if !current_owned(&artifact) {
            if fs::symlink_metadata(&artifact.path).is_ok() {
                issues.push(format!(
                    "Modified entry preserved: {}",
                    artifact.path.display()
                ));
                continue;
            }
        } else {
            let result = match artifact.kind.as_str() {
                "path" => remove_path_block(&artifact),
                "tree" => fs::remove_dir_all(&artifact.path).map_err(|e| e.to_string()),
                "link" => fs::remove_file(&artifact.path).map_err(|e| e.to_string()),
                _ => Err("Unknown owned artifact type".into()),
            };
            if let Err(error) = result {
                issues.push(error);
                continue;
            }
        }
        // Backups remain on disk; the status identifies their location. We do
        // not overwrite newer user edits when undoing an explicit migration.
        if let Some(backup) = &artifact.backup {
            issues.push(format!("Original backup preserved: {}", backup.display()));
        }
        manifest.artifacts.remove(&key);
        manifest.complete = false;
        layout.save(&manifest)?;
    }
    manifest.complete = false;
    layout.save(&manifest)?;
    let mut status = status(layout)?;
    status.complete = false;
    status.issues.extend(issues);
    Ok(status)
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::sync::atomic::{AtomicUsize, Ordering};
    fn layout() -> Layout {
        static NEXT: AtomicUsize = AtomicUsize::new(0);
        let home = std::env::temp_dir().canonicalize().unwrap().join(format!(
            "sh-install-{}-{}",
            std::process::id(),
            NEXT.fetch_add(1, Ordering::Relaxed)
        ));
        crate::private::directory(&home).unwrap();
        let bundle = home.join("Applications/StackHarbor.app");
        fs::create_dir_all(bundle.join("Contents/Resources/skill/references")).unwrap();
        fs::write(
            bundle.join("Contents/Resources/skill/SKILL.md"),
            "full skill",
        )
        .unwrap();
        fs::write(
            bundle.join("Contents/Resources/skill/references/help.md"),
            "full reference",
        )
        .unwrap();
        Layout {
            resources: bundle.join("Contents/Resources"),
            state: home.join("support"),
            bundle,
            home,
        }
    }

    struct Upgrade<'a> {
        layout: &'a Layout,
        events: Vec<&'static str>,
        status: &'static str,
        after_removal: &'static str,
        after_lock: Option<&'static str>,
        actual_lock_available: bool,
        job_absent: bool,
        fail: Option<&'static str>,
    }

    impl<'a> Upgrade<'a> {
        fn new(layout: &'a Layout, status: &'static str) -> Self {
            Self {
                layout,
                events: vec![],
                status,
                after_removal: "not_registered",
                after_lock: None,
                actual_lock_available: true,
                job_absent: status == "not_registered",
                fail: None,
            }
        }

        fn pending(&self) -> bool {
            self.layout
                .manifest()
                .unwrap()
                .engine_registration_refresh
                .as_ref()
                == Some(&self.layout.bundle)
        }

        fn run(&mut self, resume_only: bool) -> Result<bool, String> {
            repair_engine_registration(self.pending(), resume_only, self)
        }
    }

    impl EngineRegistration for Upgrade<'_> {
        type Lock = ();

        fn status(&mut self) -> Result<String, String> {
            self.events.push("read status");
            Ok(self.status.into())
        }

        fn idle_lock(&mut self) -> Result<Option<(Self::Lock, bool)>, String> {
            self.events.push("lock engine");
            if let Some(status) = self.after_lock {
                self.status = status;
            }
            Ok(self.actual_lock_available.then_some(((), self.job_absent)))
        }

        fn set_pending(&mut self, pending: bool) -> Result<(), String> {
            self.events.push(if pending {
                "record refresh"
            } else {
                "clear refresh"
            });
            let mut manifest = self.layout.manifest()?;
            MacEngineRegistration {
                layout: self.layout,
                manifest: &mut manifest,
            }
            .set_pending(pending)
        }

        fn unregister(&mut self, _: &()) -> Result<String, String> {
            self.events.push("unregister");
            assert!(
                self.pending(),
                "record the repair before asking macOS to unregister"
            );
            if self.fail == Some("unregister") {
                return Err("unregister timed out".into());
            }
            self.status = self.after_removal;
            self.events.push("unregister completed");
            Ok("unregistered_for_refresh".into())
        }

        fn refresh_bundle(&mut self) -> Result<(), String> {
            self.events.push("refresh bundle");
            if self.fail == Some("refresh bundle") {
                return Err("Launch Services timed out".into());
            }
            Ok(())
        }

        fn register(&mut self) -> Result<String, String> {
            self.events.push("register");
            assert_eq!(self.status, "not_registered");
            if self.fail == Some("register") {
                return Err("registration failed".into());
            }
            self.status = "enabled";
            Ok(self.status.into())
        }
    }

    #[test]
    fn upgrade_does_not_unregister_without_the_actual_engine_lock() {
        let layout = layout();
        let mut upgrade = Upgrade::new(&layout, "enabled");
        upgrade.actual_lock_available = false;
        assert!(!upgrade.run(false).unwrap());
        assert_eq!(upgrade.events, ["read status", "lock engine"]);
        assert!(!upgrade.pending());
        fs::remove_dir_all(layout.home).unwrap();
    }

    #[test]
    fn upgrade_never_restores_disabled_background_permission() {
        let layout = layout();
        let _lock = lock(&layout).unwrap();
        let mut disabled = Upgrade::new(&layout, "requires_approval");
        assert!(!disabled.run(false).unwrap());
        assert_eq!(disabled.events, ["read status"]);

        let mut disabled_during_refresh = Upgrade::new(&layout, "enabled");
        disabled_during_refresh.after_removal = "requires_approval";
        assert!(!disabled_during_refresh.run(false).unwrap());
        assert!(!disabled_during_refresh.events.contains(&"register"));
        assert!(!disabled_during_refresh.pending());

        disabled.set_pending(true).unwrap();
        disabled.events.clear();
        assert!(!disabled.run(true).unwrap());
        assert_eq!(disabled.events, ["read status", "clear refresh"]);
        assert!(!disabled.pending());

        let mut revoked_while_locking = Upgrade::new(&layout, "enabled");
        revoked_while_locking.after_lock = Some("requires_approval");
        assert!(!revoked_while_locking.run(false).unwrap());
        assert_eq!(
            revoked_while_locking.events,
            ["read status", "lock engine", "read status"]
        );
        fs::remove_dir_all(layout.home).unwrap();
    }

    #[test]
    fn upgrade_waits_for_unregister_before_refreshing_and_registering() {
        let layout = layout();
        let _lock = lock(&layout).unwrap();
        let mut upgrade = Upgrade::new(&layout, "enabled");
        assert!(upgrade.run(false).unwrap());
        assert_eq!(
            upgrade.events,
            [
                "read status",
                "lock engine",
                "read status",
                "record refresh",
                "unregister",
                "unregister completed",
                "read status",
                "refresh bundle",
                "read status",
                "register",
                "clear refresh",
            ]
        );
        assert!(!upgrade.pending());
        fs::remove_dir_all(layout.home).unwrap();
    }

    #[test]
    fn upgrade_resumes_from_disk_after_failures_without_a_second_unregister() {
        for failure in ["unregister", "refresh bundle", "register"] {
            let layout = layout();
            let _lock = lock(&layout).unwrap();
            let mut upgrade = Upgrade::new(&layout, "enabled");
            upgrade.fail = Some(failure);
            assert!(upgrade.run(false).is_err());
            assert!(upgrade.pending());
            if failure == "unregister" {
                assert!(!upgrade.events.contains(&"refresh bundle"));
                assert!(!upgrade.events.contains(&"register"));
                // The timeout leaves the old job and callback outstanding.
                let mut in_flight = Upgrade::new(&layout, "enabled");
                assert!(!in_flight.run(true).unwrap());
                assert!(in_flight.pending());
                let mut awaiting_job_removal = Upgrade::new(&layout, "not_registered");
                awaiting_job_removal.job_absent = false;
                assert!(!awaiting_job_removal.run(true).unwrap());
                assert!(awaiting_job_removal.pending());
                assert_eq!(
                    awaiting_job_removal.events,
                    ["read status", "lock engine", "read status"]
                );
            }

            let mut reopened = Upgrade::new(&layout, "not_registered");
            if failure == "unregister" {
                // The completion arrived after an engine request read the
                // old status, but before that request acquired the lease.
                reopened.status = "enabled";
                reopened.after_lock = Some("not_registered");
            }
            assert!(reopened.run(failure != "unregister").unwrap());
            assert_eq!(
                reopened.events,
                [
                    "read status",
                    "lock engine",
                    "read status",
                    "read status",
                    "refresh bundle",
                    "read status",
                    "register",
                    "clear refresh"
                ]
            );
            assert!(!reopened.pending());
            let mut unregistered_by_user = Upgrade::new(&layout, "not_registered");
            assert!(!unregistered_by_user.run(true).unwrap());
            assert_eq!(unregistered_by_user.events, ["read status"]);
            fs::remove_dir_all(layout.home).unwrap();
        }
    }

    #[test]
    fn installer_refuses_dmg_and_requires_current_agreement_before_writes() {
        let mut layout = layout();
        assert!(layout.installed());
        assert!(setup(&layout, false, "", false, false, None).is_err());
        assert!(!layout.state.exists());
        assert!(!layout.cli().exists());
        assert!(setup(&layout, true, "wrong", false, false, None).is_err());
        layout.bundle = PathBuf::from("/Volumes/StackHarbor/StackHarbor.app");
        assert!(!layout.installed());
        fs::remove_dir_all(layout.home).unwrap();
    }

    #[test]
    fn blocked_repair_preserves_completed_manifest_and_existing_cli() {
        let layout = layout();
        let _lock = lock(&layout).unwrap();
        let manifest = Manifest {
            installed_version: BUILD_VERSION.into(),
            accepted_at: 1,
            agreement: AgreementState {
                version: AGREEMENT_VERSION.into(),
                hash: agreement().hash,
                accepted: true,
            },
            current: Some(layout.state.join("versions/old/stackharbor")),
            complete: true,
            ..Default::default()
        };
        layout.save(&manifest).unwrap();
        owned_parent(&layout.cli()).unwrap();
        let actual = layout.home.join("user-managed-cli");
        symlink(&actual, layout.cli()).unwrap();
        let before = fs::read(layout.state.join("install.json")).unwrap();
        // Release the fixture lock even during a concurrent fork/exec.
        _lock.unlock().unwrap();
        drop(_lock);

        let result = setup(&layout, true, &agreement().hash, false, false, None).unwrap();
        assert_eq!(result.conflicts.len(), 1);
        assert_eq!(fs::read_link(layout.cli()).unwrap(), actual);
        assert_eq!(fs::read(layout.state.join("install.json")).unwrap(), before);
        fs::remove_dir_all(layout.home).unwrap();
    }

    #[test]
    fn automatic_cli_repair_refuses_unverified_version_paths() {
        let layout = layout();
        let canonical = cache_destination(&layout, b"original-cli");
        let mut manifest = Manifest::default();
        manifest.artifacts.insert(
            "cli".into(),
            Artifact {
                path: layout.cli(),
                kind: "link".into(),
                fingerprint: canonical.to_string_lossy().into_owned(),
                applied: true,
                ..Default::default()
            },
        );
        owned_parent(&layout.cli()).unwrap();
        let counterfeit = cache_destination(&layout, b"expected-content");
        atomic_write(&counterfeit, b"different content", 0o755).unwrap();
        for target in [layout.home.join("external-cli"), counterfeit] {
            symlink(&target, layout.cli()).unwrap();
            assert_eq!(conflicts(&layout, &manifest, &[]).len(), 1);
            assert!(repairable_cli_target(&layout, &manifest, &layout.cli()).is_none());
            fs::remove_file(layout.cli()).unwrap();
        }
        fs::remove_dir_all(layout.home).unwrap();
    }
    #[test]
    fn unaccepted_autostart_and_uninstall_do_not_create_state() {
        let layout = layout();
        assert!(set_autostart(&layout, true).is_err());
        assert!(!layout.state.exists());
        assert!(uninstall(&layout, &crate::engine::Engine::default(), "/unused").is_err());
        assert!(!layout.state.exists());
        fs::remove_dir_all(layout.home).unwrap();
    }
    #[test]
    fn moved_integration_parent_is_refused_before_uninstall() {
        let layout = layout();
        let _lock = lock(&layout).unwrap();
        let mut manifest = Manifest {
            accepted_at: now(),
            agreement: AgreementState {
                version: AGREEMENT_VERSION.into(),
                hash: agreement().hash,
                accepted: true,
            },
            ..Default::default()
        };
        let artifact = desired(&layout, Path::new("/cache/stackharbor"), None)
            .unwrap()
            .remove(1)
            .1;
        stage_artifact(&layout, &mut manifest, "skill", artifact, false).unwrap();
        let moved = layout.home.join("moved-agents");
        fs::rename(layout.home.join(".agents"), &moved).unwrap();
        symlink(&moved, layout.home.join(".agents")).unwrap();
        // Release the fixture lock even during a concurrent fork/exec.
        _lock.unlock().unwrap();
        drop(_lock);
        let error = uninstall(&layout, &crate::engine::Engine::default(), "/unused")
            .err()
            .unwrap();
        assert!(error.contains("Unsafe integration ancestor"));
        assert!(moved.join("skills/stackharbor/SKILL.md").exists());
        fs::remove_dir_all(layout.home).unwrap();
    }
    #[test]
    fn acceptance_timestamp_survives_resumable_manifest_save() {
        let layout = layout();
        let _lock = lock(&layout).unwrap();
        let mut manifest = Manifest {
            accepted_at: now(),
            ..Default::default()
        };
        manifest.agreement = AgreementState {
            version: AGREEMENT_VERSION.into(),
            hash: agreement().hash,
            accepted: true,
        };
        layout.save(&manifest).unwrap();
        let saved = layout.manifest().unwrap();
        assert_eq!(saved.accepted_at, manifest.accepted_at);
        assert!(saved.agreement.accepted);
        assert_eq!(saved.agreement.hash, agreement().hash);
        fs::remove_dir_all(layout.home).unwrap();
    }
    #[test]
    fn unowned_cli_is_preserved_until_explicit_backup_and_resume_is_idempotent() {
        let layout = layout();
        let _lock = lock(&layout).unwrap();
        owned_parent(&layout.cli()).unwrap();
        fs::write(layout.cli(), "user cli").unwrap();
        let cached = layout.state.join("versions/test/stackharbor");
        let artifact = Artifact {
            path: layout.cli(),
            kind: "link".into(),
            fingerprint: cached.to_string_lossy().into_owned(),
            ..Default::default()
        };
        let mut manifest = Manifest::default();
        assert!(stage_artifact(&layout, &mut manifest, "cli", artifact.clone(), false).is_err());
        assert_eq!(fs::read_to_string(layout.cli()).unwrap(), "user cli");
        stage_artifact(&layout, &mut manifest, "cli", artifact.clone(), true).unwrap();
        let backup = manifest.artifacts["cli"].backup.clone().unwrap();
        assert_eq!(fs::read_to_string(backup).unwrap(), "user cli");
        assert_eq!(fs::read_link(layout.cli()).unwrap(), cached);
        stage_artifact(&layout, &mut manifest, "cli", artifact, false).unwrap();
        assert!(matches(&manifest.artifacts["cli"]));
        fs::remove_dir_all(layout.home).unwrap();
    }
    #[test]
    fn interrupted_owned_cli_upgrade_retains_prior_ownership_for_resume() {
        let layout = layout();
        let _lock = lock(&layout).unwrap();
        let mut manifest = Manifest::default();
        let first = Artifact {
            path: layout.cli(),
            kind: "link".into(),
            fingerprint: "/cache/first/stackharbor".into(),
            ..Default::default()
        };
        stage_artifact(&layout, &mut manifest, "cli", first.clone(), false).unwrap();
        let staged = Artifact {
            fingerprint: "/cache/second/stackharbor".into(),
            previous_fingerprint: Some(first.fingerprint),
            applied: false,
            ..first
        };
        manifest.artifacts.insert("cli".into(), staged.clone());
        layout.save(&manifest).unwrap();
        let mut resumed = layout.manifest().unwrap();
        assert!(conflicts(&layout, &resumed, &[]).is_empty());
        stage_artifact(&layout, &mut resumed, "cli", staged, false).unwrap();
        assert_eq!(
            fs::read_link(layout.cli()).unwrap(),
            Path::new("/cache/second/stackharbor")
        );
        assert!(resumed.artifacts["cli"].applied);
        assert!(resumed.artifacts["cli"].previous_fingerprint.is_none());
        fs::remove_dir_all(layout.home).unwrap();
    }
    #[test]
    fn complete_skill_copied_and_modifications_are_not_owned() {
        let layout = layout();
        let _lock = lock(&layout).unwrap();
        let mut manifest = Manifest::default();
        let artifact = desired(&layout, Path::new("/cache/stackharbor"), None)
            .unwrap()
            .remove(1)
            .1;
        stage_artifact(&layout, &mut manifest, "skill", artifact, false).unwrap();
        assert!(layout.skill().join("references/help.md").is_file());
        assert!(matches(&manifest.artifacts["skill"]));
        fs::write(layout.skill().join("SKILL.md"), "user modified").unwrap();
        assert!(!matches(&manifest.artifacts["skill"]));
        let compatible = compatible_skill_paths(&layout, &manifest);
        assert_eq!(conflicts(&layout, &manifest, &compatible).len(), 1);
        fs::remove_dir_all(layout.home).unwrap();
    }
    #[test]
    fn linked_skill_reuse_requires_the_complete_bundle_tree_and_shared_target() {
        let layout = layout();
        let manifest = Manifest::default();
        let bundled = layout.resources.join("skill");
        let source = layout.home.join("source-skill");
        let other = layout.home.join("other-skill");
        copy_tree(&bundled, &source).unwrap();
        copy_tree(&bundled, &other).unwrap();
        let skill = layout.skill();
        let codex = layout.home.join(".codex/skills/stackharbor");
        let claude = layout.home.join(".claude/skills/stackharbor");
        for path in [&skill, &codex, &claude] {
            owned_parent(path).unwrap();
        }
        symlink(&source, &skill).unwrap();
        symlink("../../source-skill", &codex).unwrap();
        symlink(&skill, &claude).unwrap();
        let compatible = compatible_skill_paths(&layout, &manifest);
        assert_eq!(compatible, [skill.clone(), codex.clone(), claude.clone()]);
        assert!(conflicts(&layout, &manifest, &compatible).is_empty());

        fs::remove_file(&codex).unwrap();
        symlink(&other, &codex).unwrap();
        fs::remove_file(&claude).unwrap();
        symlink(layout.home.join("missing-skill"), &claude).unwrap();
        let compatible = compatible_skill_paths(&layout, &manifest);
        assert_eq!(compatible, [skill]);
        let found = conflicts(&layout, &manifest, &compatible);
        assert_eq!(found.len(), 2);
        assert_eq!(Path::new(&found[0].path), codex);
        assert_eq!(Path::new(&found[1].path), claude);

        fs::remove_file(source.join("references/help.md")).unwrap();
        let compatible = compatible_skill_paths(&layout, &manifest);
        assert!(compatible.is_empty());
        assert_eq!(conflicts(&layout, &manifest, &compatible).len(), 3);
        fs::remove_dir_all(layout.home).unwrap();
    }
    #[test]
    fn automatic_recovery_restores_recorded_absences_and_preserves_user_entries() {
        let layout = layout();
        fs::create_dir(layout.home.join(".codex")).unwrap();
        fs::create_dir(layout.home.join(".claude")).unwrap();
        crate::private::directory(&layout.state).unwrap();
        let cached = layout.state.join("versions/fixture/stackharbor");
        atomic_write(&cached, b"unchanged fixture cache", 0o755).unwrap();
        let targets = path_targets(&layout, ".bash_profile").unwrap();
        let mut manifest = Manifest {
            installed_version: BUILD_VERSION.into(),
            current: Some(cached.clone()),
            accepted_at: 1,
            agreement: AgreementState {
                version: AGREEMENT_VERSION.into(),
                hash: agreement().hash,
                accepted: true,
            },
            ..Default::default()
        };
        for (key, artifact) in desired(&layout, &cached, Some(&targets)).unwrap() {
            stage_artifact(&layout, &mut manifest, &key, artifact, false).unwrap();
        }
        let codex = manifest.artifacts[".codex"].path.clone();
        let claude = manifest.artifacts[".claude"].path.clone();
        fs::remove_dir_all(layout.skill()).unwrap();
        fs::remove_file(&codex).unwrap();
        fs::remove_file(&claude).unwrap();
        fs::write(&claude, "user entry").unwrap();
        fs::remove_file(&targets.zsh).unwrap();
        fs::remove_file(&targets.bash).unwrap();
        fs::write(layout.home.join(".profile"), "user login profile").unwrap();

        let mut recovery = IntegrationRecovery::default();
        restore_missing_integrations(&layout, &mut recovery).unwrap();
        assert!(recovery.restored.is_empty());
        assert!(!layout.skill().exists());
        manifest.complete = true;
        layout.save(&manifest).unwrap();
        let state = fs::read(layout.state.join("install.json")).unwrap();
        restore_missing_integrations(&layout, &mut recovery).unwrap();
        assert!(recovery.issues.is_empty());
        assert_eq!(recovery.restored, [layout.skill(), codex, targets.zsh]);
        assert_eq!(fs::read_to_string(claude).unwrap(), "user entry");
        assert!(!targets.bash.exists());
        assert_eq!(state, fs::read(layout.state.join("install.json")).unwrap());

        let mut again = IntegrationRecovery::default();
        restore_missing_integrations(&layout, &mut again).unwrap();
        assert!(again.restored.is_empty());
        assert!(again.issues.is_empty());
        fs::remove_dir_all(layout.home).unwrap();
    }
    #[test]
    fn shell_block_preserves_other_content_and_detects_modified_block() {
        let layout = layout();
        let _lock = lock(&layout).unwrap();
        let mut manifest = Manifest::default();
        let path = layout.home.join(".zprofile");
        fs::write(&path, "export ORIGINAL=1\n").unwrap();
        let artifact = Artifact {
            path: path.clone(),
            kind: "path".into(),
            fingerprint: hash(PATH_BLOCK.as_bytes()),
            ..Default::default()
        };
        stage_artifact(&layout, &mut manifest, ".zprofile", artifact.clone(), false).unwrap();
        let text = fs::read_to_string(&path).unwrap();
        assert!(text.starts_with("export ORIGINAL=1\n"));
        fs::write(&path, format!("{text}export LATER=2\n")).unwrap();
        stage_artifact(&layout, &mut manifest, ".zprofile", artifact.clone(), false).unwrap();
        assert_eq!(
            fs::read_to_string(&path)
                .unwrap()
                .matches(PATH_BLOCK)
                .count(),
            1
        );
        fs::write(
            &path,
            fs::read_to_string(&path)
                .unwrap()
                .replace("export PATH=", "export ALTERED="),
        )
        .unwrap();
        assert!(!matches(&manifest.artifacts[".zprofile"]));
        assert!(stage_artifact(&layout, &mut manifest, ".zprofile", artifact, false).is_err());
        assert!(fs::read_to_string(&path)
            .unwrap()
            .contains("export LATER=2"));
        fs::remove_dir_all(layout.home).unwrap();
    }
    fn bash_login(layout: &Layout) -> String {
        let output = Command::new("/bin/bash")
            .args([
                "--login",
                "-c",
                r#"printf '%s\n' "${STACKHARBOR_PROFILE:-none}"
case ":$PATH:" in
  *":$HOME/.local/bin:"*) printf '%s' managed ;;
  *) printf '%s' original ;;
esac"#,
            ])
            .env_clear()
            .env("HOME", &layout.home)
            .env("PATH", "/usr/bin:/bin")
            .output()
            .unwrap();
        assert!(output.status.success(), "{output:?}");
        String::from_utf8(output.stdout).unwrap()
    }
    fn stage_bash_profile(layout: &Layout, manifest: &mut Manifest) {
        let targets = path_targets(layout, bash_login_profile(layout).unwrap()).unwrap();
        let (key, artifact) = desired(layout, Path::new("/cache/stackharbor"), Some(&targets))
            .unwrap()
            .into_iter()
            .find(|(key, _)| BASH_LOGIN_PROFILES.contains(&key.as_str()))
            .unwrap();
        stage_artifact(layout, manifest, &key, artifact, false).unwrap();
    }
    #[test]
    fn bash_selection_skips_dangling_links_but_retains_symlink_write_protection() {
        let layout = layout();
        let missing = layout.home.join("missing");
        let link = layout.home.join(".bash_login");
        let profile = layout.home.join(".profile");
        symlink(&missing, &link).unwrap();
        fs::write(&profile, "export STACKHARBOR_PROFILE=fallback\n").unwrap();
        assert_eq!(bash_login(&layout), "fallback\noriginal");
        assert_eq!(bash_login_profile(&layout).unwrap(), ".profile");
        stage_bash_profile(&layout, &mut Manifest::default());
        assert_eq!(bash_login(&layout), "fallback\nmanaged");
        assert_eq!(fs::read_link(&link).unwrap(), missing);
        assert!(!layout.home.join(".bash_profile").exists());

        fs::write(&missing, "export STACKHARBOR_PROFILE=linked\n").unwrap();
        assert_eq!(bash_login_profile(&layout).unwrap(), ".bash_login");
        assert!(path_targets(&layout, ".bash_login").is_err());
        assert_eq!(bash_login(&layout), "linked\noriginal");
        fs::remove_dir_all(layout.home).unwrap();
    }
    #[test]
    fn changed_path_preview_is_rejected_before_installation_writes() {
        let layout = layout();
        let profile = layout.home.join(".profile");
        fs::write(&profile, "").unwrap();
        let preview = status(&layout).unwrap().path_targets.unwrap();
        assert_eq!(preview.bash, profile);
        let higher = layout.home.join(".bash_profile");
        fs::write(&higher, "export STACKHARBOR_PROFILE=new\n").unwrap();
        let result = setup(
            &layout,
            true,
            &agreement().hash,
            false,
            false,
            Some(preview),
        );
        assert_eq!(result.err().as_deref(), Some(PATH_TARGETS_CHANGED));
        assert!(!layout.state.exists());
        assert!(!layout.cli().exists());
        assert!(!layout.home.join(".zprofile").exists());
        assert_eq!(bash_login(&layout), "new\noriginal");
        fs::remove_dir_all(layout.home).unwrap();
    }
    #[test]
    fn written_path_blocks_do_not_require_reaching_them_in_a_login_shell() {
        let layout = layout();
        let profile = layout.home.join(".profile");
        fs::write(&profile, "export STACKHARBOR_PROFILE=early\nreturn\n").unwrap();
        let _lock = lock(&layout).unwrap();
        let targets = path_targets(&layout, ".profile").unwrap();
        let mut manifest = Manifest::default();
        for (key, artifact) in desired(&layout, Path::new("/cache/stackharbor"), Some(&targets))
            .unwrap()
            .into_iter()
            .filter(|(_, artifact)| artifact.kind == "path")
        {
            stage_artifact(&layout, &mut manifest, &key, artifact, false).unwrap();
        }
        assert!(status(&layout).unwrap().path_blocks_written);
        assert_eq!(bash_login(&layout), "early\noriginal");
        fs::remove_dir_all(layout.home).unwrap();
    }
    #[test]
    fn legacy_install_manifest_keeps_a_profile_with_unknown_creation_history() {
        let layout = layout();
        let path = layout.home.join(".bash_profile");
        fs::write(&path, PATH_BLOCK).unwrap();
        crate::private::directory(&layout.state).unwrap();
        atomic_write(
            &layout.state.join("install.json"),
            &serde_json::to_vec(&serde_json::json!({
                "artifacts": {
                    ".bash_profile": {
                        "path": path, "kind": "path",
                        "fingerprint": hash(PATH_BLOCK.as_bytes()), "applied": true
                    }
                }
            }))
            .unwrap(),
            0o600,
        )
        .unwrap();
        let mut manifest = layout.manifest().unwrap();
        stage_bash_profile(&layout, &mut manifest);
        let artifact = &layout.manifest().unwrap().artifacts[".bash_profile"];
        assert!(current_owned(artifact));
        assert!(!artifact.path_file_created);
        remove_path_block(artifact).unwrap();
        assert_eq!(fs::read_to_string(path).unwrap(), "");
        fs::remove_dir_all(layout.home).unwrap();
    }
    #[test]
    fn bash_login_keeps_its_original_profile_and_loading_order() {
        let original = "export STACKHARBOR_PROFILE=existing";
        for (index, name) in BASH_LOGIN_PROFILES.iter().enumerate() {
            let layout = layout();
            let _lock = lock(&layout).unwrap();
            let path = layout.home.join(name);
            fs::write(&path, original).unwrap();
            for lower in &BASH_LOGIN_PROFILES[index + 1..] {
                fs::write(
                    layout.home.join(lower),
                    "export STACKHARBOR_PROFILE=shadowed\n",
                )
                .unwrap();
            }
            assert_eq!(bash_login(&layout), "existing\noriginal", "{name}");

            stage_bash_profile(&layout, &mut Manifest::default());
            let mut manifest = layout.manifest().unwrap();
            stage_bash_profile(&layout, &mut manifest);
            assert_eq!(bash_login(&layout), "existing\nmanaged", "{name}");
            assert!(BASH_LOGIN_PROFILES[..index]
                .iter()
                .all(|higher| !layout.home.join(higher).exists()));
            let artifact = &layout.manifest().unwrap().artifacts[*name];
            assert!(current_owned(artifact));
            remove_path_block(artifact).unwrap();

            assert_eq!(fs::read_to_string(&path).unwrap(), original);
            assert_eq!(bash_login(&layout), "existing\noriginal", "{name}");
            for lower in &BASH_LOGIN_PROFILES[index + 1..] {
                assert_eq!(
                    fs::read_to_string(layout.home.join(lower)).unwrap(),
                    "export STACKHARBOR_PROFILE=shadowed\n"
                );
            }
            fs::remove_dir_all(layout.home).unwrap();
        }
    }
    #[test]
    fn uninstall_removes_an_unchanged_created_bash_profile_but_keeps_existing_empty_files() {
        for preexisting in [false, true] {
            let layout = layout();
            let _lock = lock(&layout).unwrap();
            let path = layout.home.join(".bash_profile");
            if preexisting {
                fs::write(&path, "").unwrap();
            }
            stage_bash_profile(&layout, &mut Manifest::default());
            stage_bash_profile(&layout, &mut layout.manifest().unwrap());
            assert_eq!(fs::read_to_string(&path).unwrap(), PATH_BLOCK);
            assert_eq!(bash_login(&layout), "none\nmanaged");
            fs::write(
                layout.home.join(".profile"),
                "export STACKHARBOR_PROFILE=fallback\n",
            )
            .unwrap();

            let artifact = &layout.manifest().unwrap().artifacts[".bash_profile"];
            assert!(current_owned(artifact));
            remove_path_block(artifact).unwrap();
            assert_eq!(path.exists(), preexisting);
            if preexisting {
                assert_eq!(fs::read_to_string(&path).unwrap(), "");
                assert_eq!(bash_login(&layout), "none\noriginal");
            } else {
                assert_eq!(bash_login(&layout), "fallback\noriginal");
            }
            fs::remove_dir_all(layout.home).unwrap();
        }
    }
    #[test]
    fn uninstall_preserves_user_content_added_to_a_created_bash_profile() {
        let layout = layout();
        let _lock = lock(&layout).unwrap();
        let mut manifest = Manifest::default();
        stage_bash_profile(&layout, &mut manifest);
        let artifact = &manifest.artifacts[".bash_profile"];
        let user_text = "export STACKHARBOR_PROFILE=added\n";
        fs::write(&artifact.path, format!("{PATH_BLOCK}{user_text}")).unwrap();
        assert!(current_owned(artifact));
        remove_path_block(artifact).unwrap();
        assert_eq!(fs::read_to_string(&artifact.path).unwrap(), user_text);
        assert_eq!(bash_login(&layout), "added\noriginal");
        fs::remove_dir_all(layout.home).unwrap();
    }
    #[test]
    fn symlink_parents_and_malicious_skill_links_are_refused() {
        let layout = layout();
        let elsewhere = layout.home.join("elsewhere");
        fs::create_dir(&elsewhere).unwrap();
        symlink(&elsewhere, layout.home.join(".local")).unwrap();
        assert!(owned_parent(&layout.cli()).is_err());
        symlink("/etc/passwd", layout.resources.join("skill/reference-link")).unwrap();
        assert!(tree_hash(&layout.resources.join("skill")).is_err());
        fs::remove_dir_all(layout.home).unwrap();
    }
    #[test]
    fn agreement_hash_covers_full_publisher_license_and_path_preview() {
        let agreement = agreement();
        assert_eq!(agreement.hash, hash(agreement.text.as_bytes()));
        assert_eq!(
            agreement.hash,
            "cdb854b2cd741dbb1ddf4c0414b12b3cabf0a5530492953ce663d98750d74a65"
        );
        assert_eq!(agreement.version, "2026-11-14");
        assert!(agreement.text_zh_cn.contains(PUBLISHER));
        assert!(agreement.text_zh_cn.contains(PATH_BLOCK));
        assert!(agreement.text_zh_cn.contains("明示或默示保证"));
        assert!(agreement.text.contains(PUBLISHER));
        assert!(agreement.text.contains(PATH_BLOCK));
        assert!(agreement.text.contains("MIT License"));
        assert!(agreement.text.contains("~/.agents/skills/stackharbor"));
    }
}
