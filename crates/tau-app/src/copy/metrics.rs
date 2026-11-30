//! Number and time words for metric amounts, scales and windows.

use std::{mem::MaybeUninit, time::Duration};

use tau_client::{Wall, telemetry::Range};

const MINUTE: i64 = 60_000;
const HOUR: i64 = 60 * MINUTE;
const DAY: i64 = 24 * HOUR;

/// An amount and its unit, as in `38.4 k tokens` or `12 req`.
pub fn amount(value: f64, unit: Option<&str>) -> String {
    let number = figure(value, unit);
    match unit {
        Some("token") if value.abs() == 1.0 => format!("{number} token"),
        Some("token") => format!("{number} tokens"),
        None | Some("" | "ms" | "USD" | "By") => number,
        Some(unit) => format!("{number} {unit}"),
    }
}

/// A strip's figure. Keep currency, duration and byte notation, but omit unit words.
pub fn figure(value: f64, unit: Option<&str>) -> String {
    let a = value.abs();
    let sign = if value < 0.0 { "-" } else { "" };
    let words = match unit {
        Some("ms") if a < 1.0 => format!("{} ms", fraction(a)),
        Some("ms") if a < 1000.0 => format!("{a:.0} ms"),
        Some("ms") if a >= 1e6 * DAY as f64 => format!("{} d", scientific(a / DAY as f64)),
        Some("ms") => crate::time::span(Duration::from_millis(a as u64)),
        Some("USD") if a >= 1e6 => format!("${}", compact(a, false)),
        Some("USD") if a >= 1.0 || a == 0.0 => format!("${a:.2}"),
        Some("USD") => format!("${}", fraction(a)),
        Some("By") => compact(a, true),
        Some("token") => compact(a, false),
        _ if a >= 1e6 => compact(a, false),
        _ if a < 1.0 => fraction(a),
        _ => grouped(a),
    };
    format!("{sign}{words}")
}

/// A scale figure with up to three significant digits and no trailing decimal zeros.
/// Zero is always `0`.
pub fn tick(value: f64, unit: Option<&str>) -> String {
    if value == 0.0 {
        return "0".into();
    }
    let (number, duration_unit) = if unit == Some("ms") {
        let (divisor, suffix) = if value.abs() >= MINUTE as f64 {
            (MINUTE as f64, "m")
        } else if value.abs() >= 1000.0 {
            (1000.0, "s")
        } else {
            (1.0, "ms")
        };
        (value / divisor, Some(suffix))
    } else {
        (value, None)
    };
    let sci = scientific(number);
    let rounded = sci.parse::<f64>().expect("decimal");
    if let Some(suffix) = duration_unit {
        let words = if (1e-12..1e6).contains(&number.abs()) {
            rounded.to_string()
        } else {
            sci
        };
        return format!("{words} {suffix}");
    }
    let raw = !rounded.is_finite() || number.abs() < 1e-12;
    let words = figure(if raw { value } else { rounded }, unit);
    let (number, suffix) = words.split_once(' ').unwrap_or((&words, ""));
    if suffix.is_empty() {
        trim_zeros(number).into()
    } else {
        format!("{} {suffix}", trim_zeros(number))
    }
}

/// The first 1, 2, 2.5, 5 or 10 step that contains the largest magnitude. Returns raw units.
pub fn scale_top(largest: f64, unit: Option<&str>) -> f64 {
    let largest = largest.abs();
    if largest == 0.0 || !largest.is_finite() {
        return 1.0;
    }
    let minute = MINUTE as f64;
    let (basis, limit) = match unit {
        Some("ms") if largest < minute => (1.0, minute),
        Some("ms") => (minute, f64::INFINITY),
        _ => (1.0, f64::INFINITY),
    };
    let power = (largest / basis).log10().floor() as i32;
    [1.0, 2.0, 2.5, 5.0, 10.0]
        .into_iter()
        .map(|step| format!("{step}e{power}").parse::<f64>().expect("decimal") * basis)
        .find(|&top| top >= largest && top.is_finite())
        .unwrap_or(largest)
        .min(limit)
}

pub fn range_words(range: Range) -> &'static str {
    match range {
        Range::Hour => "last hour",
        Range::Day => "last 24 hours",
        Range::Week => "last 7 days",
    }
}

/// The display bucket width, with `per`.
pub fn bucket_words(range: Range) -> &'static str {
    match range {
        Range::Hour => "per 1 min",
        Range::Day => "per 15 min",
        Range::Week => "per 2 h",
    }
}

/// Bucket-start labels on the window's local grid. The plot decides which labels fit.
pub fn x_labels(
    start: Wall,
    bucket_ms: i64,
    buckets: usize,
    utc_offset_min: i16,
) -> Vec<(usize, String)> {
    let step = match bucket_ms {
        60_000 => 10 * MINUTE,
        900_000 => 4 * HOUR,
        7_200_000 => DAY,
        _ => return Vec::new(),
    };
    let start = shifted(start, utc_offset_min);
    (0..buckets)
        .filter_map(|i| {
            let at = start + i as i64 * bucket_ms;
            if at.rem_euclid(step) != 0 {
                return None;
            }
            let time = shifted_calendar(at)?;
            let label = if at.rem_euclid(DAY) == 0 {
                date(&time)
            } else {
                clock(&time)
            };
            Some((i, label))
        })
        .collect()
}

/// A bucket's local time span. Print the date on another day and `now` only while filling.
pub fn bucket_span(
    start: Wall,
    end: Wall,
    now: Wall,
    utc_offset_min: i16,
    filling: bool,
) -> String {
    let local = |at| shifted(at, utc_offset_min);
    let (start, end, now) = (local(start), local(end), local(now));
    let stamp = |at: i64, relative_to: i64| {
        let Some(time) = shifted_calendar(at) else {
            return String::from("unknown time");
        };
        if at.div_euclid(DAY) == relative_to.div_euclid(DAY) {
            clock(&time)
        } else {
            format!("{} {}", date(&time), clock(&time))
        }
    };
    let a = stamp(start, now);
    let b = if filling {
        "now".into()
    } else {
        stamp(end, start)
    };
    format!("{a} to {b}")
}

fn shifted(at: Wall, offset: i16) -> i64 {
    at.0.saturating_add(i64::from(offset) * MINUTE)
}

fn shifted_calendar(shifted_ms: i64) -> Option<libc::tm> {
    let secs = shifted_ms.div_euclid(1000) as libc::time_t;
    let mut tm = MaybeUninit::uninit();
    // SAFETY: `gmtime_r` initializes `tm` when it returns a non-null pointer.
    unsafe { (!libc::gmtime_r(&secs, tm.as_mut_ptr()).is_null()).then(|| tm.assume_init()) }
}

fn clock(t: &libc::tm) -> String {
    format!("{:02}:{:02}", t.tm_hour, t.tm_min)
}

fn date(t: &libc::tm) -> String {
    let month = [
        "Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec",
    ];
    format!("{} {}", month[t.tm_mon as usize], t.tm_mday)
}

fn significant(a: f64) -> String {
    let places = if a > 0.0 && a.is_finite() {
        (2 - a.log10().floor() as i32).max(0) as usize
    } else {
        0
    };
    format!("{a:.places$}")
}

fn scientific(a: f64) -> String {
    let digits = format!("{a:.2e}");
    match digits.split_once('e') {
        Some((mantissa, exponent)) => format!("{}e{exponent}", trim_zeros(mantissa)),
        None => digits,
    }
}

fn fraction(a: f64) -> String {
    if a > 0.0 && a < 1e-12 {
        scientific(a)
    } else {
        trim_zeros(&significant(a)).into()
    }
}

fn trim_zeros(number: &str) -> &str {
    if number.contains('.') && !number.contains('e') {
        number.trim_end_matches('0').trim_end_matches('.')
    } else {
        number
    }
}

fn compact(mut a: f64, bytes: bool) -> String {
    let mut prefix = "";
    let n = if a >= 1e33 {
        scientific(a)
    } else if a < 1.0 {
        fraction(a)
    } else if a < 1000.0 {
        a.to_string()
    } else {
        for next in ["k", "M", "G", "T", "P", "E", "Z", "Y", "R", "Q"] {
            a /= 1000.0;
            prefix = next;
            if a < 1000.0 {
                break;
            }
        }
        significant(a)
    };
    if bytes {
        format!("{} {prefix}B", trim_zeros(&n))
    } else if prefix.is_empty() {
        n
    } else {
        format!("{n} {prefix}")
    }
}

fn grouped(a: f64) -> String {
    let value = a.to_string();
    let (whole, fraction) = value.split_once('.').unwrap_or((&value, ""));
    let mut out = String::new();
    for (i, digit) in whole.chars().enumerate() {
        if i != 0 && (whole.len() - i).is_multiple_of(3) {
            out.push(',');
        }
        out.push(digit);
    }
    if !fraction.is_empty() {
        out.push('.');
        out.push_str(fraction);
    }
    out
}

#[cfg(test)]
mod tests {
    use super::*;
    use tau_client::{Wall, telemetry::Range};

    #[test]
    fn amounts_keep_the_unit_and_its_precision() {
        for (value, unit, words) in [
            (0.23, Some("ms"), "0.23 ms"),
            (0.00023456, Some("ms"), "0.000235 ms"),
            (-0.00023, Some("ms"), "-0.00023 ms"),
            (1.234e21, Some("ms"), "1.43e13 d"),
            (340.0, Some("ms"), "340 ms"),
            (4_200.0, Some("ms"), "4.2 s"),
            (12_900.0, Some("ms"), "12 s"),
            (240_000.0, Some("ms"), "4 m"),
            (14.2, Some("USD"), "$14.20"),
            (0.042, Some("USD"), "$0.042"),
            (0.04213, Some("USD"), "$0.0421"),
            (-0.04213, Some("USD"), "-$0.0421"),
            (38_400.0, Some("token"), "38.4 k tokens"),
            (412_000.0, Some("token"), "412 k tokens"),
            (1_240_000.0, Some("token"), "1.24 M tokens"),
            (1.0, Some("token"), "1 token"),
            (1_200_000.0, Some("By"), "1.2 MB"),
            (1_204.0, None, "1,204"),
            (999_999.0, None, "999,999"),
            (1_234_000.0, None, "1.23 M"),
            (1.234e21, Some("req"), "1.23 Z req"),
            (1.234e21, Some("USD"), "$1.23 Z"),
            (1.234e21, Some("By"), "1.23 ZB"),
            (1e-100, Some("ms"), "1e-100 ms"),
            (1e-100, Some("USD"), "$1e-100"),
            (1e-100, Some("token"), "1e-100 tokens"),
            (1e-100, Some("By"), "1e-100 B"),
            (1e-100, None, "1e-100"),
            (1.234e100, None, "1.23e100"),
            (12.0, Some("req"), "12 req"),
            (0.125, Some("ratio"), "0.125 ratio"),
        ] {
            assert_eq!(amount(value, unit), words);
        }
    }

    #[test]
    fn figures_leave_out_unit_words_and_ticks_leave_out_trailing_zeros() {
        assert_eq!(figure(98_700.0, Some("token")), "98.7 k");
        assert_eq!(figure(8_750.0, Some("token")), "8.75 k");
        assert_eq!(figure(15_400.0, Some("token")), "15.4 k");
        assert_eq!(figure(12.0, Some("req")), "12");
        let ticks = |top, unit| [top, top / 2.0, 0.0].map(|value| tick(value, Some(unit)));
        assert_eq!(ticks(100_000.0, "token"), ["100 k", "50 k", "0"]);
        assert_eq!(ticks(600_000.0, "ms"), ["10 m", "5 m", "0"]);
        assert_eq!(tick(75_000.0, Some("ms")), "1.25 m");
        assert_eq!(tick(5_000.0, Some("token")), "5 k");
        assert_eq!(tick(0.025, Some("USD")), "$0.025");
        assert_eq!(tick(14.2, Some("USD")), "$14.2");
    }

    #[test]
    fn scale_uses_the_first_top_that_contains_the_data() {
        for (largest, unit, top) in [
            (0.0, None, 1.0),
            (76_500.0, Some("token"), 100_000.0),
            (200.0, None, 200.0),
            (203.0, None, 250.0),
            (2_600.0, None, 5_000.0),
            (0.023, Some("USD"), 0.025),
            (340.0, Some("ms"), 500.0),
            (72_000.0, Some("ms"), 120_000.0),
            (121_000.0, Some("ms"), 150_000.0),
            (480_000.0, Some("ms"), 600_000.0),
        ] {
            assert_eq!(scale_top(largest, unit), top);
        }
    }

    #[test]
    fn duration_scales_count_in_minutes_if_the_top_would_pass_a_minute() {
        for (largest, top, labels) in [
            (50_000.0, 50_000.0, ["50 s", "25 s", "0"]),
            (55_000.0, 60_000.0, ["1 m", "30 s", "0"]),
            (59_000.0, 60_000.0, ["1 m", "30 s", "0"]),
            (60_000.0, 60_000.0, ["1 m", "30 s", "0"]),
            (61_000.0, 120_000.0, ["2 m", "1 m", "0"]),
            (72_000.0, 120_000.0, ["2 m", "1 m", "0"]),
            (121_000.0, 150_000.0, ["2.5 m", "1.25 m", "0"]),
        ] {
            let actual_top = scale_top(largest, Some("ms"));
            assert_eq!(actual_top, top, "largest {largest} ms");
            assert_eq!(
                [actual_top, actual_top / 2.0, 0.0].map(|value| tick(value, Some("ms"))),
                labels,
                "largest {largest} ms"
            );
        }
    }

    #[test]
    fn ticks_round_to_three_significant_digits() {
        for (value, unit, label) in [
            (1e-100, Some("ms"), "1e-100 ms"),
            (1.234e21, Some("ms"), "2.06e16 m"),
            (1.234e100, Some("By"), "1.23e100 B"),
            (1.23e-20, Some("USD"), "$1.23e-20"),
            (9.999e-13, Some("USD"), "$1e-12"),
            (9.999e-13, None, "1e-12"),
            (-9.999e-13, Some("By"), "-1e-12 B"),
            (100_000.0, Some("ms"), "1.67 m"),
            (125_000.0, Some("ms"), "2.08 m"),
            (-12_345.678, Some("ms"), "-12.3 s"),
            (1.234_567, Some("ms"), "1.23 ms"),
            (0.123_456, Some("token"), "0.123"),
            (12.345_67, Some("By"), "12.3 B"),
            (123.456, Some("USD"), "$123"),
            (1_234.567, None, "1,230"),
        ] {
            assert_eq!(tick(value, unit), label, "{value} {unit:?}");
        }
    }

    #[test]
    fn range_and_bucket_words_match_each_other() {
        for (range, words, bucket) in [
            (Range::Hour, "last hour", "per 1 min"),
            (Range::Day, "last 24 hours", "per 15 min"),
            (Range::Week, "last 7 days", "per 2 h"),
        ] {
            assert_eq!(range_words(range), words);
            assert_eq!(bucket_words(range), bucket);
        }
    }

    #[test]
    fn labels_align_to_local_midnight_and_clock_steps_not_the_window_start() {
        let words = |start, width, count| x_labels(Wall(start), width, count, -300);
        assert_eq!(
            words(1_794_070_800_000, 7_200_000, 84),
            [
                (6, "Nov 8"),
                (18, "Nov 9"),
                (30, "Nov 10"),
                (42, "Nov 11"),
                (54, "Nov 12"),
                (66, "Nov 13"),
                (78, "Nov 14")
            ]
            .map(|(i, s)| (i, s.into()))
        );
        assert_eq!(
            words(1_794_606_300_000, 900_000, 96),
            [
                (13, "20:00"),
                (29, "Nov 14"),
                (45, "04:00"),
                (61, "08:00"),
                (77, "12:00"),
                (93, "16:00")
            ]
            .map(|(i, s)| (i, s.into()))
        );
        assert_eq!(
            words(1_794_653_100_000, 60_000, 60),
            [
                (5, "05:50"),
                (15, "06:00"),
                (25, "06:10"),
                (35, "06:20"),
                (45, "06:30"),
                (55, "06:40")
            ]
            .map(|(i, s)| (i, s.into()))
        );
    }

    #[test]
    fn readout_names_the_date_when_needed_and_now_only_while_filling() {
        let now = Wall(1_794_692_700_000);
        let span = |start, end, filling| bucket_span(Wall(start), Wall(end), now, -300, filling);
        assert_eq!(
            span(1_794_589_200_000, 1_794_596_400_000, false),
            "Nov 13 12:00 to 14:00"
        );
        assert_eq!(
            span(1_794_691_800_000, 1_794_692_700_000, true),
            "16:30 to now"
        );
        assert_eq!(
            span(1_794_631_500_000, 1_794_632_400_000, false),
            "Nov 13 23:45 to Nov 14 00:00"
        );
    }
}
