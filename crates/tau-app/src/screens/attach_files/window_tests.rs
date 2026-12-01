use super::tests::tempdir;
use std::fs;

#[test]
fn native_picker_reviews_then_confirms_and_navigation_cancels_late_answers() {
    use crate::app::{App, Stage, testing::click};
    use rune::{FileDialogKind, Runtime};
    fn applied(a: &mut App, snapshots: Vec<tau_client::AttachmentSnapshot>) {
        let names: Vec<_> = snapshots
            .iter()
            .map(|s| s.reference().name.clone())
            .collect();
        a.say(format!("attached {}", names.join(",")));
    }
    fn wait(rt: &mut Runtime<App>, key: &str) {
        let until = std::time::Instant::now() + std::time::Duration::from_secs(3);
        loop {
            rt.update_if(super::poll);
            rt.frame(0.02);
            if rt
                .elements()
                .iter()
                .any(|el| el.key.as_deref() == Some(key) && !el.exiting)
            {
                return;
            }
            assert!(
                std::time::Instant::now() < until,
                "missing {key}: {:?}",
                rt.state.echo
            );
            std::thread::yield_now();
        }
    }
    let dir = tempdir().unwrap();
    fs::write(dir.path().join("a.txt"), b"a").unwrap();
    fs::write(dir.path().join("b.txt"), b"b").unwrap();
    let mut a = App::default();
    a.show(Stage::Start);
    let fonts =
        rune::text::TextSystem::new(crate::assets::fonts().unwrap(), crate::theme::FAMILIES);
    let mut rt = Runtime::with_text(
        a,
        |a, _| super::button(a.theme(), a, applied),
        (640., 480.),
        rune::Env::new(true, 1.),
        fonts,
    );
    rt.frame(0.01);
    for confirm in [false, true] {
        click(&mut rt, "attach-folder");
        assert!(rt.state.attach_files.active());
        assert_eq!(rt.file_dialog().unwrap().0, FileDialogKind::Folder);
        rt.resolve_file_dialog(Some(dir.path().canonicalize().unwrap()))
            .unwrap();
        wait(&mut rt, "attach-confirm");
        assert!(rt.state.attach_files.active());
        click(&mut rt, "attach-toggle-a.txt");
        click(
            &mut rt,
            if confirm {
                "attach-confirm"
            } else {
                "attach-cancel"
            },
        );
        wait(&mut rt, "attach-file");
        assert!(!rt.state.attach_files.active());
        assert_eq!(
            rt.state.echo.as_deref(),
            confirm.then_some("attached b.txt")
        );
    }
    rt.state.echo = None;
    click(&mut rt, "attach-file");
    assert_eq!(rt.file_dialog().unwrap().0, FileDialogKind::Open);
    rt.state.show(Stage::Item(crate::open::Item::Conversation {
        project: "p".into(),
        id: 1,
    }));
    rt.resolve_file_dialog(Some(dir.path().join("a.txt")))
        .unwrap();
    wait(&mut rt, "attach-file");
    assert!(rt.state.echo.is_none());
}
