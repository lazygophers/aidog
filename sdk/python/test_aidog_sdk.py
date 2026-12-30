import json
import pathlib
import unittest

from aidog_sdk import mask, matcher, validate

CASES = json.loads((pathlib.Path(__file__).parent.parent / "testcases.json").read_text("utf-8"))


class SharedCases(unittest.TestCase):
    def test_validate(self):
        self.assertTrue(CASES["validate"])
        for c in CASES["validate"]:
            with self.subTest(**c):
                self.assertEqual(validate(c["name"], c["input"]), c["valid"])

    def test_match(self):
        self.assertTrue(CASES["match"])
        for c in CASES["match"]:
            with self.subTest(**c):
                self.assertEqual(matcher(c["pattern"]).search(c["text"]) is not None, c["match"])

    def test_mask(self):
        self.assertTrue(CASES["mask"])
        for c in CASES["mask"]:
            with self.subTest(**c):
                self.assertEqual(mask(matcher(c["pattern"]), c["text"], c["replacement"]), c["want"])


if __name__ == "__main__":
    unittest.main()
