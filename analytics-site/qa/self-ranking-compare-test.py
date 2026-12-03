#!/usr/bin/env python3
"""Hermetic tests for the isolated comparison script's window contract."""
import contextlib
import importlib.util
import io
import json
import os
from pathlib import Path
import unittest
from unittest.mock import patch

spec = importlib.util.spec_from_file_location("compare", Path(__file__).with_name("self-ranking-compare.py"))
compare = importlib.util.module_from_spec(spec)
spec.loader.exec_module(compare)

class CompareWindowTest(unittest.TestCase):
    def run_main(self, dates, drift=False):
        calls=[]
        def fake_fetch(base, params, headers, timeout):
            calls.append((base,dict(params)))
            if "page" in params:
                self.assertEqual(params["start_date"],params["end_date"])
            row={"id":1,"name":"fixture","quota":10}
            response={"success":True,"data":[row]}
            if "page" in params:
                response["pagination"]={"page":params["page"],"page_size":params["page_size"],"total":1,"total_pages":1}
            snapshot=None if base=="http://old.test" else ("changed" if drift and "page" in params else "snapshot")
            return response,1.0,snapshot
        argv=["compare","--ack","isolated-test","--old","http://old.test","--new","http://new.test"]+dates
        stdout=io.StringIO()
        with patch.object(compare,"fetch",fake_fetch), patch.object(compare.sys,"argv",argv), patch.dict(os.environ,{"ANALYTICS_COMPARE_USER_ID":"1","ANALYTICS_COMPARE_AUTHORIZATION":"fixture"},clear=True), contextlib.redirect_stdout(stdout):
            result=compare.main()
        return result,calls,[json.loads(line) for line in stdout.getvalue().splitlines()]

    def test_month_window_uses_unlimited_and_daily_pagination(self):
        rc,calls,report=self.run_main(["--from-date","2024-10-01","--to-date","2024-11-01","--page-date","2024-10-01","--page-date","2024-10-31"])
        self.assertEqual(rc,0)
        month=[p for _,p in calls if p["start_date"]=="2024-10-01" and p["end_date"]=="2024-10-31"]
        self.assertEqual(len(month),8)
        self.assertTrue(all(p["limit"]==0 and "page" not in p for p in month))
        self.assertTrue(all(len(r["pagination_checks"])==2 for r in report))

    def test_single_day_legacy_argument(self):
        rc,calls,report=self.run_main(["--date","2024-10-01"])
        self.assertEqual(rc,0)
        self.assertEqual(len(calls),16)
        self.assertTrue(all("old_pages_ms" in r for r in report))

    def test_snapshot_drift_is_failure(self):
        rc,_,report=self.run_main(["--date","2024-10-01"],drift=True)
        self.assertEqual(rc,1)
        self.assertTrue(all(not r["ok"] for r in report))

if __name__=="__main__":
    unittest.main()
