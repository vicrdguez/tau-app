use serde_json::{Value, json};
use tau_client::Wall;
use tau_client::telemetry::*;

fn query(range: Range, offset: i16) -> MetricQuery {
    MetricQuery {
        project: "one".into(),
        metric: "work".into(),
        range,
        utc_offset_min: offset,
    }
}

#[test]
fn windows_end_on_the_next_local_edge() {
    for (range, offset, now, start, end) in [
        (Range::Day, 5, 600_000, -84_900_000, 1_500_000),
        (Range::Day, -5, 300_001, -85_200_000, 1_200_000),
        (Range::Week, 90, -5_400_000, -603_000_000, 1_800_000),
        (Range::Week, -90, 5_400_001, -592_200_000, 12_600_000),
    ] {
        let q = query(range, offset);
        assert_eq!(q.window(Wall(now)), (Wall(start), Wall(end)));
        assert_eq!(
            q.body(Wall(now)),
            json!({"project":"one","name":"work","startMin":start})
        );
    }
}

fn row(at: i64, attrs: Value, n: u64) -> Value {
    json!({"intervalMs":at,"attributes":attrs,"name":"work","kind":"histogram","unit":"ms","count":1,"sum":n,"min":n,"max":n})
}

fn cube(rows: &[Value]) -> Cube {
    Cube::build(
        rows,
        &query(Range::Hour, 0),
        Wall(3_550_000),
        Some((Kind::Counter, Some("token"))),
    )
}

#[test]
fn rows_land_in_their_window_and_bad_rows_do_not_hide_good_ones() {
    let good = row(60_000, json!({"model":"b"}), 2);
    let mut missing = good.clone();
    missing.as_object_mut().unwrap().remove("intervalMs");
    let mut count = good.clone();
    count["count"] = json!("2");
    let mut attrs = good.clone();
    attrs["attributes"] = json!(false);
    let mut bad_stat = good.clone();
    bad_stat["sum"] = json!("?");
    let c = cube(&[
        row(-1, json!({}), 9),
        row(0, json!({}), 1),
        missing,
        count,
        attrs,
        bad_stat,
        good,
        row(3_600_000, json!({}), 10),
    ]);
    assert_eq!(
        (c.start, c.width_ms, c.buckets, c.unreadable),
        (Wall(0), 60_000, 60, 4)
    );
    assert_eq!(
        (c.kind, c.unit.as_deref()),
        (Some(Kind::Histogram), Some("ms"))
    );
    assert_eq!(c.keys(), ["model".to_string()].into());
    let s = series(&c, &Attrs::new(), None);
    assert_eq!(s.all[0].unwrap().sum, Some(1.));
    assert_eq!(s.all[1].unwrap().sum, Some(2.));
    assert_eq!(s.whole.unwrap().count, 2);
    let empty = cube(&[]);
    assert_eq!(
        (empty.kind, empty.unit.as_deref()),
        (Some(Kind::Counter), Some("token"))
    );
    let s = series(&empty, &Attrs::new(), Some("model"));
    assert_eq!(s.all, vec![None; 60]);
    assert_eq!(s.whole, None);
    assert!(s.strips.is_empty());
}

#[test]
fn recently_ended_bucket_waits_for_the_flush() {
    let q = query(Range::Hour, 0);
    assert_eq!(Cube::build(&[], &q, Wall(63_000), None).settled, 58);
    assert_eq!(Cube::build(&[], &q, Wall(90_000), None).settled, 59);
}

#[test]
fn null_statistics_poison_the_merge_but_keep_the_count() {
    let mut unknown = row(10_000, json!({}), 1);
    for stat in ["sum", "min", "max"] {
        unknown[stat] = Value::Null;
    }
    let c = cube(&[unknown, row(0, json!({"model":"a"}), 5)]);
    let s = series(&c, &Attrs::new(), Some("model"));
    let unknown = Bucket {
        count: 1,
        sum: None,
        min: None,
        max: None,
    };
    assert_eq!(s.strips[1].cells[0], Some(unknown));
    assert_eq!(
        s.all[0],
        Some(Bucket {
            count: 2,
            ..unknown
        })
    );
    assert_eq!(s.whole, s.all[0]);
}

#[test]
fn histogram_mean_uses_the_measurement_count() {
    let mut three = row(0, json!({}), 0);
    for (key, n) in [("count", 3), ("sum", 60), ("min", 10), ("max", 30)] {
        three[key] = json!(n);
    }
    let c = cube(&[three, row(10_000, json!({}), 100)]);
    let b = series(&c, &Attrs::new(), None).all[0].unwrap();
    for (stat, n) in [
        (Stat::Mean, 40.),
        (Stat::Count, 4.),
        (Stat::Total, 160.),
        (Stat::Min, 10.),
        (Stat::Max, 100.),
    ] {
        assert_eq!(stat.of(&b), Some(n));
    }
}

#[test]
fn filters_require_every_pair_and_split_puts_missing_last() {
    let c = cube(&[
        row(0, json!({"x":1,"y":2,"model":"b"}), 3),
        row(60_000, json!({"x":1,"y":2,"model":"b"}), 5),
        row(0, json!({"x":1,"y":2,"model":"a"}), 7),
        row(60_000, json!({"x":1,"y":2}), 11),
        row(0, json!({"x":1}), 13),
        row(0, json!({"x":1,"y":3}), 17),
        row(0, json!({"y":2}), 19),
    ]);
    let keep = serde_json::from_value(json!({"x":1,"y":2})).unwrap();
    let s = series(&c, &keep, Some("model"));
    assert_eq!(
        s.strips
            .iter()
            .map(|s| (s.value.as_ref().map(AttrValue::label), s.whole.unwrap().sum))
            .collect::<Vec<_>>(),
        [
            (Some("a".into()), Some(7.)),
            (Some("b".into()), Some(8.)),
            (None, Some(11.))
        ]
    );
    assert_eq!(s.all[0].unwrap().sum, Some(10.));
    assert_eq!(s.all[1].unwrap().sum, Some(16.));
    assert_eq!(s.whole.unwrap().sum, Some(26.));
}

#[test]
fn attribute_values_keep_their_json_types() {
    assert_ne!(
        AttrValue::from_json(&json!("1")),
        AttrValue::from_json(&json!(1))
    );
    for (json, label) in [
        (json!("one"), "one"),
        (json!(1), "1"),
        (json!(["x", "y"]), "[\"x\",\"y\"]"),
        (json!(true), "true"),
    ] {
        let attr: AttrValue = serde_json::from_value(json.clone()).unwrap();
        assert_eq!(attr.label(), label);
        assert_eq!(attr.json(), json);
        assert_eq!(serde_json::to_value(attr).unwrap(), json);
    }
    for bad in [Value::Null, json!({}), json!([{}])] {
        assert!(AttrValue::from_json(&bad).is_none());
    }
}

#[test]
fn catalogue_skips_bad_definitions_and_orders_project_sources() {
    let mut items = vec![json!(0)];
    for source in ["pi-durable", "one", "pi-ai", "absent", "tau", "two"] {
        items.push(json!({"source":source,"schema":{"metrics":{
            (source):{"kind":"counter","description":"Work finished","unit":"job","attributes":{"state":{"description":"Result","values":["done",1]}}},
            "future":{"kind":"gauge","description":"Future"},"no_desc":{"kind":"counter"}}}}));
    }
    let cat = Catalogue::parse(&json!({"items":items}));
    assert_eq!(cat.metrics.len(), 6);
    let def = cat.get("two").unwrap();
    assert_eq!(
        def.attributes[0]
            .values
            .iter()
            .map(AttrValue::json)
            .collect::<Vec<_>>(),
        [json!("done"), json!(1)]
    );
    let project =
        serde_json::from_value(json!({"project":"p","workdir":"/p","extensions":["two","one"]}))
            .unwrap();
    assert_eq!(
        cat.for_project(&project)
            .iter()
            .map(|m| m.name.as_str())
            .collect::<Vec<_>>(),
        ["two", "one", "tau", "pi-ai", "pi-durable"]
    );
}
