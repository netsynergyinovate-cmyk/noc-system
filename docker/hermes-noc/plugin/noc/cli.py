"""Pintu CLI untuk model: python3 /opt/data/plugins/noc/cli.py <perintah> [argumen]."""
import importlib.util
import os
import sys

p = os.path.join(os.path.dirname(os.path.abspath(__file__)), "__init__.py")
spec = importlib.util.spec_from_file_location("noc", p)
m = importlib.util.module_from_spec(spec)
spec.loader.exec_module(m)

if len(sys.argv) < 2 or sys.argv[1] not in m.COMMANDS:
    print("Perintah: " + ", ".join(m.COMMANDS))
    sys.exit(2)
print(m._safe(m.COMMANDS[sys.argv[1]][0], False)(" ".join(sys.argv[2:])))  # tanpa label: dipakai model, yang diberi label Hermes
