import unittest

from lint import check, load_text


class BuiltinShadowTest(unittest.TestCase):
    def collisions(self, sequence, context, shadows):
        keymap = load_text(f'''
[contexts]
global = ""
reader = "global"
chart = "reader"
[builtin]
reader_motions = ["h", "gg"]
[groups]
"g" = "goto"
[[command]]
id = "chart.time"
ex = "chart-time"
desc = "move the time cursor"
tier = "local"
kind = "motion"
ctx = ["{context}"]
keys = [{{ mode = "n", ctx = "{context}", seq = "{sequence}"{shadows} }}]
''')
        return [v.rule for v in check(keymap) if v.rule == "KL2"]

    def test_only_an_explicit_exact_child_shadow_can_replace_a_builtin(self):
        shadow = ', shadows = "parent"'
        self.assertEqual(self.collisions("h", "chart", shadow), [])
        self.assertEqual(self.collisions("h", "chart", ""), ["KL2"])
        self.assertEqual(self.collisions("g", "chart", shadow), ["KL2"])
        self.assertEqual(self.collisions("h", "reader", shadow), ["KL2"])
