use aidog_middleware_sdk::{mask, matcher, validate};
use serde_json::Value;

#[test]
fn shared_cases() {
    let cases: Value = serde_json::from_str(include_str!("../../testcases.json")).unwrap();
    let list = |key: &str| {
        let list = cases[key].as_array().unwrap();
        assert!(!list.is_empty());
        list.iter()
    };
    let s = |case: &Value, key: &str| case[key].as_str().unwrap().to_owned();
    for c in list("validate") {
        let got = validate(&s(c, "name"), &s(c, "input"));
        assert_eq!(got, c["valid"].as_bool().unwrap(), "{c}");
    }
    for c in list("match") {
        let got = matcher(&s(c, "pattern")).unwrap().is_match(&s(c, "text"));
        assert_eq!(got, c["match"].as_bool().unwrap(), "{c}");
    }
    for c in list("mask") {
        let re = matcher(&s(c, "pattern")).unwrap();
        let text = s(c, "text");
        assert_eq!(mask(&re, &text, &s(c, "replacement")), s(c, "want"), "{c}");
    }
}
