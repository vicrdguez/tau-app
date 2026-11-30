use super::*;
use crate::copy::metrics::{figure, tick};

#[derive(Clone, Copy, Debug)]
struct Case {
    width: f32,
    layout: &'static str,
    unit: Option<&'static str>,
    value: f64,
    histogram: bool,
}

const LABEL: &str = "A workflow name much longer than even the widest strip label column";

impl Case {
    fn words(self) -> String {
        let mean = figure(self.value, self.unit);
        if self.histogram {
            format!("mean {mean} · max {}", figure(self.value * 1.5, self.unit))
        } else {
            mean
        }
    }

    fn view(self) -> El {
        let words = self.words();
        let buckets = [if self.histogram {
            Bucket::Band {
                min: 0.2,
                mean: 0.5,
                max: 0.8,
            }
        } else {
            Bucket::Value(0.5)
        }; 60];
        let strips = [LABEL, "second workflow"].map(|label| Strip {
            label,
            figure: &words,
            buckets: &buckets,
        });
        let labels = (0..60)
            .step_by(10)
            .map(|i| (i, format!("12:{i:02}")))
            .collect::<Vec<_>>();
        let ticks = [self.value, self.value / 2.0, 0.0].map(|v| tick(v, self.unit));
        let layout = match self.layout {
            "full" => Layout::Full {
                ticks: ticks.each_ref().map(String::as_str),
                labels: &labels,
            },
            "split" => Layout::Split { labels: &labels },
            "peek" => Layout::Peek,
            "pin" => Layout::Pin,
            _ => unreachable!(),
        };
        col().child(view(
            Theme::of(crate::theme::Variant::Ember),
            self.width,
            &Figure {
                mark: if self.histogram {
                    Mark::Band
                } else {
                    Mark::Bars
                },
                strips: &strips,
                cursor: None,
                filling_from: 60,
                description: "Measured chart",
            },
            layout,
        ))
    }

    fn check(self, elements: &[rune::ElementInfo]) -> Result<(), String> {
        let [x, y, w, h] = elements
            .iter()
            .find(|e| e.label.as_deref() == Some("Measured chart"))
            .unwrap()
            .rect;
        let texts: Vec<_> = elements.iter().filter(|e| e.role == "text").collect();
        let plots: Vec<_> = elements.iter().filter(|e| e.role == "image").collect();
        assert_eq!(w, self.width);
        let strips = matches!(self.layout, "peek" | "split");
        assert_eq!(plots.len(), if strips { 2 } else { 1 });
        for plot in &plots {
            if plot.rect[2] < self.width / 4.0 {
                return Err(format!("plot only {} wide", plot.rect[2]));
            }
        }
        for (i, text) in texts.iter().enumerate() {
            let [a, b, c, d] = text.rect;
            if a < x || b < y || a + c > x + w || b + d > y + h {
                return Err(format!("{:?} outside chart: {:?}", text.text, text.rect));
            }
            for other in texts[..i].iter().chain(&plots) {
                let [l, t, w, h] = other.rect;
                if a < l + w && l < a + c && b < t + h && t < b + d {
                    return Err(format!("{:?} overlaps {:?}", text.text, other.text));
                }
            }
            if text.text.as_deref().is_some_and(|s| s.starts_with("12:"))
                && a + c > plots[0].rect[0] + plots[0].rect[2]
            {
                return Err("time label past end of plot".into());
            }
        }
        let count = |s: &str| {
            texts
                .iter()
                .filter(|e| e.text.as_deref() == Some(s))
                .count()
        };
        if matches!(self.layout, "full" | "split") && count("12:00") != 1 {
            return Err("first time label missing".into());
        }
        if self.layout == "split"
            && self.width == 700.0
            && self.histogram
            && self.value == 340.0
            && self.unit == Some("ms")
            && plots[0].rect[0] != x + 136.0
        {
            return Err("wide figure should switch the split label from 180 to 120".into());
        }
        let words = self.words();
        if self.layout == "peek" && self.width == 392.0 && self.histogram {
            if self.unit == Some("ms") && self.value == 340.0 && count(&words) != 2 {
                return Err("figure wrapped before the label narrowed".into());
            }
            if self.unit == Some("USD")
                && self.value == 1.234e-9
                && (plots[0].rect[0] != x + 72.0 + 12.0 || count(&words) != 0)
            {
                return Err("long figure did not wrap at the minimum label width".into());
            }
        }
        if strips
            && (count(LABEL) != 1
                || (count(&words) != 2
                    && !words
                        .split_once(" · ")
                        .is_some_and(|(a, b)| count(a) == 2 && count(b) == 2)))
        {
            return Err("strip label or figure missing".into());
        }
        Ok(())
    }
}

#[test]
fn rendered_chart_layout_sweep() {
    let mut case = Case {
        width: 392.0,
        layout: "peek",
        unit: None,
        value: 0.0,
        histogram: false,
    };
    let fonts =
        rune::text::TextSystem::new(crate::assets::fonts().unwrap(), crate::theme::FAMILIES);
    let mut rt = rune::Runtime::with_text(
        case,
        |c, _| c.view(),
        (1300.0, 420.0),
        rune::Env::new(true, 1.0),
        fonts,
    );
    let mut failures = Vec::new();
    let mut total = 0;
    for width in [392.0, 500.0, 700.0, 1300.0] {
        for layout in ["peek", "split", "full", "pin"] {
            for unit in [
                Some("ms"),
                Some("USD"),
                Some("token"),
                Some("By"),
                None,
                Some("req"),
            ] {
                for value in [0.0, 1.234e-9, 0.23456, 340.0, 1.234e6, 1.234e21] {
                    for histogram in [false, true] {
                        case = Case {
                            width,
                            layout,
                            unit,
                            value,
                            histogram,
                        };
                        rt.update(|state, _| *state = case);
                        // Inspect settled bounds, not Rune's transition from the previous case.
                        rt.frame(2.0 * total as f64);
                        rt.frame(2.0 * total as f64 + 1.0);
                        if let Err(reason) = case.check(&rt.elements()) {
                            failures.push(format!("{case:?}: {reason}"));
                        }
                        total += 1;
                    }
                }
            }
        }
    }
    assert!(
        failures.is_empty(),
        "{} of {total} cases failed; first failures:\n{}",
        failures.len(),
        failures
            .iter()
            .take(8)
            .cloned()
            .collect::<Vec<_>>()
            .join("\n")
    );
}
