"""Native age decryption for the Coffer SDK.

Implements the age v1 file format's decrypt path with the standard
library plus `cryptography`: the ``mlkem768x25519`` (X-Wing) recipient
stanza - HPKE (RFC 9180) base mode with KEM 0x647a, HKDF-SHA256 and
ChaCha20-Poly1305 - plus the classic X25519 stanza, header MAC, and the
chunked STREAM payload. Nothing shells out; no age CLI is needed.

The wire details follow the Go reference implementation (filippo.io/age
v1.4.0 and filippo.io/hpke v0.4.0), which also produced the vault's
ciphertexts; the test suite decrypts CLI-generated fixtures, so the
cross-implementation contract is pinned.
"""

from __future__ import annotations

import base64
import hashlib
import hmac
import io

from cryptography.hazmat.primitives import hashes
from cryptography.hazmat.primitives.asymmetric.x25519 import (
    X25519PrivateKey,
    X25519PublicKey,
)
from cryptography.hazmat.primitives.asymmetric import mlkem
from cryptography.hazmat.primitives.ciphers.aead import ChaCha20Poly1305
from cryptography.hazmat.primitives.kdf.hkdf import HKDF, HKDFExpand

_CHUNK = 64 * 1024
_TAG = 16
_ENC_CHUNK = _CHUNK + _TAG

_PQ_LABEL = b"age-encryption.org/mlkem768x25519"
_X25519_LABEL = b"age-encryption.org/v1/X25519"
# The X-Wing finalizer label (draft-ietf-hpke-pq), as raw bytes.
_XWING_LABEL = b"\\./" + b"/^\\"

_MLKEM_CT = 1088  # ML-KEM-768 ciphertext size
_X25519_PT = 32   # X25519 public key size

_HPKE_SID = b"HPKE" + (0x647A).to_bytes(2, "big") + (0x0001).to_bytes(2, "big") + (0x0003).to_bytes(2, "big")


class AgeError(Exception):
    pass


# ---------------------------------------------------------------------------
# bech32 (decode only, per the BIP-173 reference algorithm)
# ---------------------------------------------------------------------------

_BECH32_CHARSET = "qpzry9x8gf2tvdw0s3jn54khce6mua7l"


def _bech32_polymod(values: list[int]) -> int:
    gen = [0x3B6A57B2, 0x26508E6D, 0x1EA119FA, 0x3D4233DD, 0x2A1462B3]
    chk = 1
    for v in values:
        b = chk >> 25
        chk = (chk & 0x1FFFFFF) << 5 ^ v
        for i in range(5):
            chk ^= gen[i] if ((b >> i) & 1) else 0
    return chk


def _bech32_hrp_expand(hrp: str) -> list[int]:
    return [x >> 5 for x in hrp.encode()] + [0] + [x & 31 for x in hrp.encode()]


def _bech32_convertbits(data: list[int], frombits: int, tobits: int) -> bytes:
    acc = 0
    bits = 0
    ret = bytearray()
    maxv = (1 << tobits) - 1
    for value in data:
        if value < 0 or (value >> frombits):
            raise AgeError("invalid bech32 value")
        acc = (acc << frombits) | value
        bits += frombits
        while bits >= tobits:
            bits -= tobits
            ret.append((acc >> bits) & maxv)
    if bits >= frombits or ((acc << (tobits - bits)) & maxv):
        raise AgeError("invalid bech32 padding")
    return bytes(ret)


def _bech32_decode(s: str) -> tuple[str, bytes]:
    if any(ord(c) < 33 or ord(c) > 126 for c in s):
        raise AgeError("invalid bech32 character")
    if s.lower() != s and s.upper() != s:
        raise AgeError("mixed case bech32")
    s = s.lower()
    pos = s.rfind("1")
    if pos < 1 or pos + 7 > len(s):
        # Note: no BIP-173 90-char limit - age keys exceed it.
        raise AgeError("invalid bech32 string")
    hrp = s[:pos]
    data = [_BECH32_CHARSET.index(c) for c in s[pos + 1:]]
    if _bech32_polymod(_bech32_hrp_expand(hrp) + data) != 1:
        raise AgeError("invalid bech32 checksum")
    return hrp, _bech32_convertbits(data[:-6], 5, 8)


# ---------------------------------------------------------------------------
# header parsing
# ---------------------------------------------------------------------------

class _Stanza:
    __slots__ = ("type", "args", "body")

    def __init__(self, type_: str, args: list[str], body: bytes):
        self.type = type_
        self.args = args
        self.body = body


def _b64_decode(s: bytes | str) -> bytes:
    """age uses base64.RawStdEncoding (no padding); Python needs it re-added."""
    if isinstance(s, str):
        s = s.encode()
    s = s.strip()
    return base64.b64decode(s + b"=" * (-len(s) % 4), validate=True)


def _b64(data: bytes) -> bytes:
    return base64.b64encode(data)  # for MAC re-encode comparison


def _parse_header(data: bytes) -> tuple[list[_Stanza], bytes, bytes, bytes]:
    """Returns (stanzas, mac_bytes, header_without_footer, rest_after_header)."""
    stream = io.BytesIO(data)
    intro = stream.readline()
    if intro != b"age-encryption.org/v1\n":
        raise AgeError("unexpected header introduction")
    stanzas: list[_Stanza] = []
    without_mac = io.BytesIO()
    without_mac.write(intro)
    while True:
        line = stream.readline()
        if not line:
            raise AgeError("unexpected EOF in header")
        if line.startswith(b"---"):
            without_mac.write(b"---")
            parts = line.split()
            if len(parts) != 2:
                raise AgeError("malformed footer")
            mac = _b64_decode(parts[1])
            rest = stream.read()
            return stanzas, mac, without_mac.getvalue(), rest
        without_mac.write(line)
        if not line.startswith(b"-> "):
            raise AgeError("unexpected header line")
        fields = line.decode().rstrip("\n").split(" ")
        stype = fields[1]
        args = fields[2:]
        body = bytearray()
        while True:
            pos = stream.tell()
            bline = stream.readline()
            if not bline.endswith(b"\n"):
                raise AgeError("unexpected EOF in stanza body")
            # A body ends at a blank line, the next stanza, or the footer.
            if bline == b"\n" or bline.startswith(b"-> ") or bline.startswith(b"---"):
                stream.seek(pos)
                if bline == b"\n":
                    # Blank separator belongs to the stanza (Go's Marshal
                    # writes it after each stanza body).
                    without_mac.write(bline)
                    stream.readline()
                break
            without_mac.write(bline)
            try:
                body += _b64_decode(bline)
            except Exception as e:
                raise AgeError(f"invalid stanza body base64: {e}") from e
        stanzas.append(_Stanza(stype, args, bytes(body)))


# ---------------------------------------------------------------------------
# crypto helpers
# ---------------------------------------------------------------------------

def _hkdf(info: bytes, ikm: bytes, salt: bytes | None, length: int) -> bytes:
    """Full HKDF (extract+expand) - used for the age header/payload keys."""
    return HKDF(algorithm=hashes.SHA256(), length=length, salt=salt, info=info).derive(ikm)


def _extract(sid: bytes, salt: bytes | None, label: bytes, input_key: bytes = b"") -> bytes:
    """HPKE labeledExtract: HKDF-Extract ONLY (the PRK is used as-is).

    The salt is the HMAC key (the shared secret for "secret"; nil for the
    hash pseudo-labels). Go's hkdf.Extract maps a nil salt to hash-size
    zero bytes (not to the HMAC empty-key padding).
    """
    if salt is None:
        salt = b"\x00" * 32
    labeled = b"HPKE-v1" + sid + label + input_key
    return hmac.new(salt, labeled, hashlib.sha256).digest()


def _expand(sid: bytes, prk: bytes, label: bytes, info: bytes, length: int) -> bytes:
    """HPKE labeledExpand: pure expand from an existing PRK."""
    full = length.to_bytes(2, "big") + b"HPKE-v1" + sid + label + info
    return HKDFExpand(algorithm=hashes.SHA256(), length=length, info=full).derive(prk)


def _hybrid_keys(seed: bytes) -> tuple[object, X25519PrivateKey, bytes]:
    """Expands the 32-byte X-Wing seed into (mlkem, x25519, pkT).

    Go's X-Wing reads the ML-KEM seed (64 bytes) and then the X25519 seed
    (32 bytes) as one continuous SHAKE256 stream; Python's digest() calls
    are independent re-reads, so a single longer digest is sliced instead.
    """
    out = hashlib.shake_256(seed).digest(64 + 32)
    mlk = mlkem.MLKEM768PrivateKey.from_seed_bytes(out[:64])
    x = X25519PrivateKey.from_private_bytes(out[64:96])
    return mlk, x, x.public_key().public_bytes_raw()


def _unwrap_pq(stanza: _Stanza, seed: bytes) -> bytes | None:
    """Opens an mlkem768x25519 stanza with the hybrid identity; None = wrong identity."""
    if stanza.type != "mlkem768x25519" or len(stanza.args) != 1:
        return None
    try:
        enc = _b64_decode(stanza.args[0])
    except Exception:
        raise AgeError("invalid mlkem768x25519 recipient encoding")
    if len(enc) != _MLKEM_CT + _X25519_PT:
        raise AgeError("invalid mlkem768x25519 encapsulated key size")
    if len(stanza.body) != 16 + 16:
        return None  # wrong-size body can't hold the wrapped file key
    ct_pq, ct_t = enc[:_MLKEM_CT], enc[_MLKEM_CT:]

    mlk, x, pk_t = _hybrid_keys(seed)
    ss_pq = mlk.decapsulate(ct_pq)
    ss_t = x.exchange(X25519PublicKey.from_public_bytes(ct_t))
    ss = hashlib.sha3_256(ss_pq + ss_t + ct_t + pk_t + _XWING_LABEL).digest()

    psk_id_hash = _extract(_HPKE_SID, None, b"psk_id_hash")
    info_hash = _extract(_HPKE_SID, None, b"info_hash", _PQ_LABEL)
    ks_ctx = b"\x00" + psk_id_hash + info_hash
    secret = _extract(_HPKE_SID, ss, b"secret")
    key = _expand(_HPKE_SID, secret, b"key", ks_ctx, 32)
    nonce = _expand(_HPKE_SID, secret, b"base_nonce", ks_ctx, 12)
    try:
        return ChaCha20Poly1305(key).decrypt(nonce, stanza.body, None)
    except Exception:
        return None


def _unwrap_x25519(stanza: _Stanza, sk: X25519PrivateKey) -> bytes | None:
    if stanza.type != "X25519" or len(stanza.args) != 1:
        return None
    try:
        ephemeral = _b64_decode(stanza.args[0])
    except Exception:
        raise AgeError("invalid X25519 recipient encoding")
    if len(ephemeral) != 32 or len(stanza.body) != 32:
        return None
    shared = sk.exchange(X25519PublicKey.from_public_bytes(ephemeral))
    salt = ephemeral + sk.public_key().public_bytes_raw()
    key = _hkdf(info=_X25519_LABEL, ikm=shared, salt=salt, length=32)
    try:
        return ChaCha20Poly1305(key).decrypt(b"\x00" * 12, stanza.body, None)
    except Exception:
        return None


# ---------------------------------------------------------------------------
# public API
# ---------------------------------------------------------------------------

def parse_identity(identity: str) -> bytes | X25519PrivateKey:
    """Parses one AGE-SECRET-KEY-... line into its decrypt key material."""
    for line in identity.splitlines():
        line = line.strip()
        if not line or line.startswith("#"):
            continue
        hrp, key = _bech32_decode(line)
        if hrp == "age-secret-key-pq-":
            if len(key) != 32:
                raise AgeError("invalid hybrid secret key length")
            return key
        if hrp == "age-secret-key-":
            if len(key) != 32:
                raise AgeError("invalid X25519 secret key length")
            return X25519PrivateKey.from_private_bytes(key)
        raise AgeError(f"unknown secret key type {hrp!r}")
    raise AgeError("no secret key found in identity")


def decrypt(identity: str, ciphertext: bytes) -> bytes:
    """Decrypts one age v1 file in memory. Raises AgeError on any failure."""
    key_material = parse_identity(identity) if isinstance(identity, str) else identity
    stanzas, mac, header_no_footer, rest = _parse_header(ciphertext)
    if not stanzas:
        raise AgeError("no recipient stanzas")

    file_key: bytes | None = None
    for stanza in stanzas:
        if isinstance(key_material, bytes):
            file_key = _unwrap_pq(stanza, key_material)
        else:
            file_key = _unwrap_x25519(stanza, key_material)
        if file_key is not None and len(file_key) == 16:
            break
        file_key = None
    if file_key is None:
        raise AgeError("no identity matched a recipient stanza")

    hmac_key = _hkdf(info=b"header", ikm=file_key, salt=None, length=32)
    expected = hmac.new(hmac_key, header_no_footer, hashlib.sha256).digest()
    if not hmac.compare_digest(expected, mac):
        raise AgeError("bad header MAC")

    if len(rest) < 16:
        raise AgeError("missing payload nonce")
    nonce16, payload = rest[:16], rest[16:]
    stream_key = _hkdf(info=b"payload", ikm=file_key, salt=nonce16, length=32)
    aead = ChaCha20Poly1305(stream_key)

    out = bytearray()
    counter = 0
    view = memoryview(payload)
    while True:
        chunk = view[:_ENC_CHUNK]
        if len(chunk) == 0:
            raise AgeError("truncated payload: missing final chunk")
        last = len(chunk) < _ENC_CHUNK
        nonce = counter.to_bytes(12, "big")
        if last:
            nonce = bytes([*nonce[:11], 1])
        try:
            out += aead.decrypt(nonce, chunk, None)
        except Exception:
            raise AgeError(f"failed to decrypt payload chunk {counter}")
        if last:
            view = view[len(chunk):]
            if len(view) != 0:
                raise AgeError("trailing data after final chunk")
            return bytes(out)
        view = view[_ENC_CHUNK:]
        counter += 1
