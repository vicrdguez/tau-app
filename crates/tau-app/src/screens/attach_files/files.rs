use rustix::fd::OwnedFd;
use rustix::fs::{AtFlags, Dir, FileType, Mode, OFlags, open, openat, statat};
use std::ffi::OsStr;
use std::fs::File;
use std::io::{self, Read};
use std::os::unix::ffi::OsStrExt;
use std::path::{Component, Path, PathBuf};
use tau_client::AttachmentSnapshot;

pub(super) const MAX_FILES: usize = 128;
const MAX_BYTES: u64 = 16 * 1024 * 1024;
const MAX_ENTRIES: usize = 4096;
const MAX_DEPTH: usize = 32;
const DIR: OFlags = OFlags::RDONLY
    .union(OFlags::DIRECTORY)
    .union(OFlags::NOFOLLOW)
    .union(OFlags::CLOEXEC);

#[derive(Clone, Copy)]
pub(super) enum Kind {
    File,
    Folder,
}

#[derive(Clone, Debug)]
pub(super) struct Candidate {
    path: PathBuf,
    pub(super) name: String,
}

fn problem(msg: &str) -> io::Error {
    io::Error::other(msg)
}

// macOS presents these system directories by their public names in native dialogs.
fn physical_path(path: &Path) -> PathBuf {
    #[cfg(target_os = "macos")]
    for (alias, actual) in [("/tmp", "/private/tmp"), ("/var", "/private/var")] {
        if let Ok(relative) = path.strip_prefix(alias) {
            return Path::new(actual).join(relative);
        }
    }
    path.to_owned()
}

fn directory(path: &Path) -> io::Result<OwnedFd> {
    let mut parts = path.components();
    if parts.next() != Some(Component::RootDir) {
        return Err(problem("Choose an absolute client path."));
    }
    let mut dir = open("/", DIR, Mode::empty())?;
    for part in parts {
        let Component::Normal(name) = part else {
            return Err(problem("Choose a path without '..'."));
        };
        if name.as_bytes().starts_with(b".") {
            return Err(problem("Hidden folders cannot be attached."));
        }
        dir = openat(&dir, name, DIR, Mode::empty())?;
    }
    Ok(dir)
}

fn parent(path: &Path) -> io::Result<(OwnedFd, &OsStr)> {
    let name = path
        .file_name()
        .ok_or_else(|| problem("Choose a regular file."))?;
    Ok((directory(path.parent().unwrap_or(path))?, name))
}

fn utf8(path: &Path) -> io::Result<String> {
    path.to_str()
        .map(str::to_owned)
        .ok_or_else(|| problem("A filename is not valid UTF-8. Choose individual files instead."))
}

pub(super) fn scan(path: &Path, kind: Kind) -> io::Result<Vec<Candidate>> {
    let path = physical_path(path);
    match kind {
        Kind::File => {
            let (dir, name) = parent(&path)?;
            let stat = statat(&dir, name, AtFlags::SYMLINK_NOFOLLOW)?;
            if FileType::from_raw_mode(stat.st_mode) != FileType::RegularFile {
                return Err(problem(
                    "Choose a regular file, not a link or special file.",
                ));
            }
            Ok(vec![Candidate {
                name: utf8(Path::new(name))?,
                path,
            }])
        }
        Kind::Folder => list_folder(&path, MAX_ENTRIES),
    }
}

pub(super) fn list_folder(root: &Path, mut budget: usize) -> io::Result<Vec<Candidate>> {
    fn visit(
        root: &Path,
        relative: &Path,
        dir: OwnedFd,
        depth: usize,
        budget: &mut usize,
        rows: &mut Vec<Candidate>,
    ) -> io::Result<()> {
        if depth > MAX_DEPTH {
            return Err(problem("Folder is too deep. Choose a subfolder."));
        }
        for entry in Dir::read_from(&dir)? {
            let entry = entry?;
            let name = entry.file_name();
            if matches!(name.to_bytes(), b"." | b"..") {
                continue;
            }
            *budget = budget
                .checked_sub(1)
                .ok_or_else(|| problem("Folder has too many entries. Choose a subfolder."))?;
            if name.to_bytes().starts_with(b".") {
                continue;
            }
            let child = relative.join(OsStr::from_bytes(name.to_bytes()));
            let stat = statat(&dir, name, AtFlags::SYMLINK_NOFOLLOW)?;
            match FileType::from_raw_mode(stat.st_mode) {
                FileType::Directory => visit(
                    root,
                    &child,
                    openat(&dir, name, DIR, Mode::empty())?,
                    depth + 1,
                    budget,
                    rows,
                )?,
                FileType::RegularFile => rows.push(Candidate {
                    path: root.join(&child),
                    name: utf8(&child)?,
                }),
                _ => (),
            }
        }
        Ok(())
    }
    let mut rows = Vec::new();
    visit(
        root,
        Path::new(""),
        directory(root)?,
        0,
        &mut budget,
        &mut rows,
    )?;
    if rows.is_empty() {
        return Err(problem("No visible regular files in this folder."));
    }
    rows.sort_unstable_by(|a, b| a.name.cmp(&b.name));
    Ok(rows)
}

pub(super) fn capture(rows: &[Candidate]) -> Result<Vec<AttachmentSnapshot>, String> {
    if rows.is_empty() || rows.len() > MAX_FILES {
        return Err("Choose between 1 and 128 files.".into());
    }
    let mut remaining = MAX_BYTES;
    let mut files = Vec::new();
    for row in rows {
        let open_file = || -> io::Result<_> {
            let (dir, name) = parent(&row.path)?;
            let stat = statat(&dir, name, AtFlags::SYMLINK_NOFOLLOW)?;
            if FileType::from_raw_mode(stat.st_mode) != FileType::RegularFile {
                return Err(problem("Not a regular file."));
            }
            let flags = OFlags::RDONLY | OFlags::NOFOLLOW | OFlags::NONBLOCK | OFlags::CLOEXEC;
            let file = File::from(openat(dir, name, flags, Mode::empty())?);
            let meta = file.metadata()?;
            if !meta.is_file() {
                return Err(problem("Not a regular file."));
            }
            Ok((file, meta.len(), meta.modified()?))
        };
        let (file, size, modified) = open_file().map_err(|e| format!("{}: {e}", row.name))?;
        remaining = remaining
            .checked_sub(size)
            .ok_or("Selected files exceed 16 MiB.")?;
        files.push((&row.name, file, size, modified));
    }
    files
        .into_iter()
        .map(|(name, file, size, modified)| {
            let mut bytes = Vec::new();
            (&file)
                .take(size + 1)
                .read_to_end(&mut bytes)
                .map_err(|e| format!("{name}: {e}"))?;
            if bytes.len() as u64 != size
                || file.metadata().and_then(|m| m.modified()).ok() != Some(modified)
            {
                return Err(format!("{name} changed while being read. Choose it again."));
            }
            AttachmentSnapshot::from_bytes(name.clone(), &bytes)
        })
        .collect()
}
