import os
import shutil
import socket
import tempfile
import unittest
from unittest import mock

import stack


def listen(port):
    s = socket.socket()
    s.bind(("127.0.0.1", port))
    s.listen()
    return s


def unused_ports(count):
    sockets = []
    for port in stack.PORTS:
        try:
            sockets.append(listen(port))
        except OSError:
            continue
        if len(sockets) == count:
            break
    ports = [s.getsockname()[1] for s in sockets]
    for s in sockets:
        s.close()
    return ports


class Ports(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.a, self.b = os.path.join(tmp.name, "a"), os.path.join(tmp.name, "b")
        os.mkdir(self.a)
        os.mkdir(self.b)
        patch = mock.patch.object(stack, "PORTS_DIR", os.path.join(tmp.name, "ports"))
        patch.start()
        self.addCleanup(patch.stop)
        self.p, self.q = unused_ports(2)

    def reserve(self, run, *ports):
        with mock.patch.multiple(stack, RUN=run, PORTS=ports):
            return stack.reserve_port()

    def test_two_stacks_forced_on_one_port_both_start(self):
        a = self.reserve(self.a, self.p)
        # Nothing listens on a yet: b must not get it all the same.
        with self.assertRaises(SystemExit):
            self.reserve(self.b, self.p)
        b = self.reserve(self.b, self.p, self.q)
        with listen(a), listen(b):
            pass

    def test_listened_port_is_not_given(self):
        with listen(self.p), self.assertRaises(SystemExit):
            self.reserve(self.a, self.p)

    def test_release_gives_back_only_this_stack_ports(self):
        self.reserve(self.a, self.p)
        self.reserve(self.b, self.q)
        with mock.patch.object(stack, "RUN", self.a):
            stack.release_ports()
        self.assertEqual(self.reserve(self.b, self.p), self.p)
        with self.assertRaises(SystemExit):
            self.reserve(self.a, self.q)

    def test_reservation_of_a_removed_stack_does_not_count(self):
        self.reserve(self.a, self.p)
        shutil.rmtree(self.a)
        self.assertEqual(self.reserve(self.b, self.p), self.p)


if __name__ == "__main__":
    unittest.main()
