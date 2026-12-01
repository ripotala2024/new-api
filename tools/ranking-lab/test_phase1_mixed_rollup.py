import unittest
from datetime import date
from phase1_mixed_rollup import MixedDayRollup, day_bounds
from phase3_incremental import Query, aggregate_shared, compare_values, DailyRollup, normalize_event

class MixedDayTest(unittest.TestCase):
    def setUp(self):
        self.start,self.mid=day_bounds(date(2026,11,26))
        self.next=day_bounds(date(2026,11,27))[1]
        self.third=day_bounds(date(2026,11,28))[1]
        self.rows=[
            {"id":1,"source_id":"0","site":"site-1","created_at":self.mid-1,"request_id":"r","type":5,"user":"a","channel":"c1"},
            {"id":2,"source_id":0,"site":"site-1","created_at":self.mid+1,"request_id":"r","type":2,"quota":10,"user":"a","channel":"c2"},
            {"id":3,"source_id":0,"site":"site-2","created_at":self.mid+1,"request_id":"r","type":2,"quota":100,"user":"b"},
            {"id":4,"source_id":0,"site":"site-1","created_at":self.next+1,"type":2,"quota":7,"user":"a"},
        ]
        self.state,_=MixedDayRollup("site-1").apply(self.rows)

    def assert_matches(self,state,query):
        actual,plan=state.query(query)
        expected,_=aggregate_shared(list(state.events.values()),query)
        self.assertEqual(compare_values(actual,expected),[])
        return actual,plan

    def test_china_midnight_partial_full_and_cross_day(self):
        self.assertEqual(len(self.state.events),4)
        before,_=self.assert_matches(self.state,Query(self.mid-1,self.mid-1))
        self.assertEqual(before["statistics_card"]["error_count"],1)
        result,plan=self.assert_matches(self.state,Query(self.mid-1,self.next+1))
        self.assertEqual(result["statistics_card"]["request_count"],3)
        self.assertEqual(plan["rollup_days"],["2026-11-27"])
        self.assertEqual(plan["fact_days"],["2026-11-26","2026-11-28"])
        self.assertEqual(plan["fact_scan_events"],2)

    def test_filter_scope_and_unknown_scope(self):
        actual,plan=self.assert_matches(self.state,Query(self.start,self.third-1,"site-1-only",filters=(("user","a"),)))
        self.assertEqual(actual["statistics_card"]["quota"],17)
        self.assertEqual(plan["rollup_days"],[])
        with self.assertRaises(ValueError):
            self.state.query(Query(self.start,self.third-1,"untrusted"))

    def test_backfill_and_moved_day_rebuild_only_dirty_days(self):
        old=self.state
        candidate,stats=old.apply([{**self.rows[1],"quota":15,"created_at":self.mid-2}])
        self.assertEqual(stats["dirty_days"],["2026-11-26","2026-11-27"])
        self.assertIs(old.buckets[date(2026,11,28)],candidate.buckets[date(2026,11,28)])
        a,_=self.assert_matches(old,Query(self.start,self.third-1))
        b,_=self.assert_matches(candidate,Query(self.start,self.third-1))
        self.assertEqual(b["statistics_card"]["quota"]-a["statistics_card"]["quota"],5)
        _,stats=candidate.apply([{**self.rows[1],"quota":15,"created_at":self.mid-2}])
        self.assertEqual(stats["dirty_days"],[])

    def test_legacy_rollup_rejects_restricted_context(self):
        rows=[normalize_event(self.rows[0])]
        result,plan=DailyRollup(rows).query(Query(0,86400-1,"site-2-only"))
        self.assertFalse(plan["used_rollup"])
        self.assertEqual(result["rankings"],{})
