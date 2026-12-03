use super::files::{Kind, capture, scan};
use std::fs;
pub(super) fn tempdir() -> std::io::Result<tempfile::TempDir> {
    tempfile::Builder::new().prefix("picker").tempdir()
}

#[test]
fn folder_review_copies_only_checked_relative_names_and_keeps_their_bytes() {
    let dir = tempdir().unwrap();
    let root = dir.path().canonicalize().unwrap();
    fs::create_dir(root.join("sub")).unwrap();
    fs::create_dir(root.join(".git")).unwrap();
    fs::write(root.join(".git/config"), b"private").unwrap();
    fs::write(root.join("sub/keep.txt"), b"original").unwrap();
    fs::write(root.join("skip.txt"), b"skip").unwrap();
    #[cfg(unix)]
    {
        std::os::unix::fs::symlink(&root, root.join("loop")).unwrap();
        std::os::unix::fs::symlink(root.join("skip.txt"), root.join("alias")).unwrap();
        let _socket = std::os::unix::net::UnixListener::bind(root.join("socket")).unwrap();
    }
    let listing = scan(&root, Kind::Folder).unwrap();
    let names: Vec<_> = listing.iter().map(|x| x.name.as_str()).collect();
    assert_eq!(names, ["skip.txt", "sub/keep.txt"]);
    fs::remove_file(root.join("skip.txt")).unwrap();
    assert!(
        capture(&listing).is_err(),
        "a partial selection cannot succeed"
    );
    let selection = capture(&listing[1..]).unwrap();
    fs::write(root.join("sub/keep.txt"), b"changed").unwrap();
    assert_eq!(selection.len(), 1);
    assert_eq!(selection[0].reference().name, "sub/keep.txt");
    assert_eq!(selection[0].bytes(), b"original");
}

#[test]
fn file_dialog_uses_only_the_filename_and_requires_a_regular_file() {
    let dir = tempdir().unwrap();
    let root = dir.path().canonicalize().unwrap();
    let path = root.join("file.txt");
    fs::write(&path, b"one").unwrap();
    let picked = capture(&scan(&path, Kind::File).unwrap()).unwrap();
    assert_eq!(picked[0].reference().name, "file.txt");
    assert_eq!(picked[0].bytes(), b"one");
    assert!(scan(&path, Kind::Folder).is_err());
    assert!(scan(&root, Kind::File).is_err());
    assert!(scan(&root.join("missing"), Kind::File).is_err());
}

#[cfg(unix)]
#[test]
fn cannot_replace_selected_ancestor_with_a_link_or_pick_a_hidden_folder() {
    let dir = tempdir().unwrap();
    let root = dir.path().canonicalize().unwrap();
    for name in ["visible", ".private"] {
        fs::create_dir(root.join(name)).unwrap();
        fs::write(root.join(name).join("x"), name).unwrap();
    }
    let listing = scan(&root, Kind::Folder).unwrap();
    fs::rename(root.join("visible"), root.join("original")).unwrap();
    std::os::unix::fs::symlink(root.join(".private"), root.join("visible")).unwrap();
    assert!(capture(&listing).is_err());
    assert!(scan(&root.join("visible"), Kind::Folder).is_err());
    assert!(scan(&root.join("visible/x"), Kind::File).is_err());
    assert!(scan(&root.join(".private"), Kind::Folder).is_err());
}

#[test]
fn large_folders_can_be_narrowed_but_an_over_limit_selection_cannot_be_copied() {
    let dir = tempdir().unwrap();
    let root = dir.path().canonicalize().unwrap();
    for i in 0..129 {
        fs::write(root.join(i.to_string()), b"x").unwrap();
    }
    let listing = scan(&root, Kind::Folder).unwrap();
    assert!(capture(&listing).is_err());
    assert_eq!(capture(&listing[..128]).unwrap().len(), 128);
    let a = fs::File::create(root.join("0")).unwrap();
    a.set_len(16 * 1024 * 1024).unwrap();
    assert!(
        capture(&listing[..2]).is_err(),
        "total, not just per-file limit"
    );
    assert!(capture(&[]).is_err());
}

#[test]
fn refuses_an_incomplete_scan_even_if_all_encountered_entries_are_directories() {
    let dir = tempdir().unwrap();
    let root = dir.path().canonicalize().unwrap();
    for name in ["a", "b", "c"] {
        fs::create_dir(root.join(name)).unwrap();
    }
    assert!(
        super::files::list_folder(&root, 2)
            .unwrap_err()
            .to_string()
            .contains("too many entries")
    );
}
