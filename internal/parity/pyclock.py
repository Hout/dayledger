"""Run the Python CLI with the clock fixed at DAYLEDGER_NOW; used by the parity tests."""

import os
import sys
from datetime import datetime

from dayledger import api, cli, config, dayedit, db, demo

NOW = datetime.fromisoformat(os.environ["DAYLEDGER_NOW"]).timestamp()


class Fixed(datetime):
    @classmethod
    def now(cls, tz=None):
        return cls.fromtimestamp(NOW, tz)


for module in (api, cli, config, dayedit, db, demo):
    vars(module)["datetime"] = Fixed

sys.exit(cli.main())
