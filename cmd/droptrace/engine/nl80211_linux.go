// SPDX-License-Identifier: GPL-3.0-or-later

package engine

import (
	"encoding/binary"
	"errors"
	"syscall"
)

// A minimal nl80211 client (#21), standard library only: the Wi-Fi network
// an adapter is connected to (NL80211_CMD_GET_INTERFACE's SSID) and its
// signal (NL80211_CMD_GET_STATION's, for the access point). It asks the
// kernel over generic netlink, which needs no special rights; `iw` isn't
// needed, and often isn't installed.

const (
	genlIDCtrl          = 0x10 // GENL_ID_CTRL
	ctrlCmdGetFamily    = 3    // CTRL_CMD_GETFAMILY
	ctrlAttrFamilyID    = 1    // CTRL_ATTR_FAMILY_ID
	ctrlAttrFamilyName  = 2    // CTRL_ATTR_FAMILY_NAME
	nl80211CmdGetIface  = 5    // NL80211_CMD_GET_INTERFACE
	nl80211CmdGetSta    = 17   // NL80211_CMD_GET_STATION
	nl80211AttrIfindex  = 3    // NL80211_ATTR_IFINDEX
	nl80211AttrStaInfo  = 21   // NL80211_ATTR_STA_INFO
	nl80211AttrSSID     = 52   // NL80211_ATTR_SSID
	nl80211StaInfSignal = 7    // NL80211_STA_INFO_SIGNAL (s8, dBm)
	genlHdrLen          = 4
	nlaHdrLen           = 4
)

// nl80211Link is the SSID an adapter is connected to ("" when it isn't) and
// the access point's signal in dBm (ok when known).
func nl80211Link(ifindex int) (ssid string, dBm int, ok bool) {
	c, err := dialGenl()
	if err != nil {
		return "", 0, false
	}
	defer c.close()
	fam, err := c.family("nl80211")
	if err != nil {
		return "", 0, false
	}
	idx := nlAttr(nl80211AttrIfindex, binary.LittleEndian.AppendUint32(nil, uint32(ifindex))) // #nosec G115 -- an interface index, a small positive number
	msgs, err := c.request(fam, nl80211CmdGetIface, 0, idx)
	if err != nil {
		return "", 0, false
	}
	for _, m := range msgs {
		if v, found := nlFind(m, nl80211AttrSSID); found {
			ssid = string(v)
		}
	}
	if ssid == "" {
		return "", 0, false
	}
	msgs, err = c.request(fam, nl80211CmdGetSta, syscall.NLM_F_DUMP, idx)
	if err != nil {
		return ssid, 0, false
	}
	for _, m := range msgs {
		if info, found := nlFind(m, nl80211AttrStaInfo); found {
			if sig, found := nlFind(info, nl80211StaInfSignal); found && len(sig) >= 1 {
				return ssid, int(int8(sig[0])), true // #nosec G115 -- the kernel sends the signal as a signed byte (dBm)
			}
		}
	}
	return ssid, 0, false
}

type genlConn struct {
	fd  int
	seq uint32
}

func dialGenl() (*genlConn, error) {
	fd, err := syscall.Socket(syscall.AF_NETLINK, syscall.SOCK_RAW|syscall.SOCK_CLOEXEC, syscall.NETLINK_GENERIC)
	if err != nil {
		return nil, err
	}
	tv := syscall.Timeval{Sec: 2}
	syscall.SetsockoptTimeval(fd, syscall.SOL_SOCKET, syscall.SO_RCVTIMEO, &tv)
	if err := syscall.Bind(fd, &syscall.SockaddrNetlink{Family: syscall.AF_NETLINK}); err != nil {
		syscall.Close(fd)
		return nil, err
	}
	return &genlConn{fd: fd}, nil
}

func (c *genlConn) close() { syscall.Close(c.fd) }

// family is a generic netlink family's ID.
func (c *genlConn) family(name string) (uint16, error) {
	msgs, err := c.request(genlIDCtrl, ctrlCmdGetFamily, 0, nlAttr(ctrlAttrFamilyName, append([]byte(name), 0)))
	if err != nil {
		return 0, err
	}
	for _, m := range msgs {
		if v, found := nlFind(m, ctrlAttrFamilyID); found && len(v) >= 2 {
			return binary.LittleEndian.Uint16(v), nil
		}
	}
	return 0, errors.New("no family ID")
}

// request sends one generic netlink request and returns each answer's
// attributes (past the generic netlink header).
func (c *genlConn) request(family uint16, cmd uint8, flags uint16, attrs []byte) ([][]byte, error) {
	c.seq++
	msg := genlMessage(family, flags|syscall.NLM_F_REQUEST|syscall.NLM_F_ACK, c.seq, cmd, attrs)
	if err := syscall.Sendto(c.fd, msg, 0, &syscall.SockaddrNetlink{Family: syscall.AF_NETLINK}); err != nil {
		return nil, err
	}
	var out [][]byte
	buf := make([]byte, 32*1024)
	for {
		n, _, err := syscall.Recvfrom(c.fd, buf, 0)
		if err != nil {
			return nil, err
		}
		done, err := parseGenl(buf[:n], c.seq, &out)
		if err != nil || done {
			return out, err
		}
	}
}

// genlMessage is a netlink header, a generic netlink header and attrs.
func genlMessage(family, flags uint16, seq uint32, cmd uint8, attrs []byte) []byte {
	b := make([]byte, syscall.NLMSG_HDRLEN+genlHdrLen, syscall.NLMSG_HDRLEN+genlHdrLen+len(attrs))
	binary.LittleEndian.PutUint32(b[0:4], uint32(syscall.NLMSG_HDRLEN+genlHdrLen+len(attrs))) // #nosec G115 -- a netlink request of a few dozen bytes
	binary.LittleEndian.PutUint16(b[4:6], family)
	binary.LittleEndian.PutUint16(b[6:8], flags)
	binary.LittleEndian.PutUint32(b[8:12], seq)
	b[syscall.NLMSG_HDRLEN] = cmd
	b[syscall.NLMSG_HDRLEN+1] = 1 // version
	return append(b, attrs...)
}

// parseGenl reads the messages in one datagram, adding each answer's
// attributes to out. done is the end of the answer: the ACK or NLMSG_DONE.
func parseGenl(b []byte, seq uint32, out *[][]byte) (done bool, err error) {
	for len(b) >= syscall.NLMSG_HDRLEN {
		l := int(binary.LittleEndian.Uint32(b[0:4]))
		typ := binary.LittleEndian.Uint16(b[4:6])
		if l < syscall.NLMSG_HDRLEN || l > len(b) {
			return true, errors.New("a damaged netlink message")
		}
		body := b[syscall.NLMSG_HDRLEN:l]
		if binary.LittleEndian.Uint32(b[8:12]) == seq {
			switch typ {
			case syscall.NLMSG_DONE:
				return true, nil
			case syscall.NLMSG_ERROR:
				if len(body) >= 4 {
					if code := int32(binary.LittleEndian.Uint32(body[0:4])); code != 0 { // #nosec G115 -- netlink's error code is a signed 32-bit number
						return true, syscall.Errno(-code) // #nosec G115 -- an errno from the kernel
					}
				}
				return true, nil // the ACK
			default:
				// An answer. A single one's ACK follows it, and a dump ends
				// with NLMSG_DONE.
				if len(body) >= genlHdrLen {
					// A copy: the buffer is read into again.
					*out = append(*out, append([]byte(nil), body[genlHdrLen:]...))
				}
			}
		}
		if nlAlign(l) >= len(b) { // the last message, maybe without its padding
			break
		}
		b = b[nlAlign(l):]
	}
	return false, nil
}

func nlAlign(n int) int { return (n + 3) &^ 3 }

// nlAttr is one netlink attribute.
func nlAttr(typ uint16, v []byte) []byte {
	b := make([]byte, nlaHdrLen, nlAlign(nlaHdrLen+len(v)))
	binary.LittleEndian.PutUint16(b[0:2], uint16(nlaHdrLen+len(v))) // #nosec G115 -- an attribute of a few bytes
	binary.LittleEndian.PutUint16(b[2:4], typ)
	b = append(b, v...)
	for len(b)%4 != 0 {
		b = append(b, 0)
	}
	return b
}

// nlFind is an attribute's value among attrs (nested attributes are attrs too).
func nlFind(attrs []byte, typ uint16) ([]byte, bool) {
	for len(attrs) >= nlaHdrLen {
		l := int(binary.LittleEndian.Uint16(attrs[0:2]))
		t := binary.LittleEndian.Uint16(attrs[2:4]) & 0x3fff // without NLA_F_NESTED and NLA_F_NET_BYTEORDER
		if l < nlaHdrLen || l > len(attrs) {
			return nil, false
		}
		if t == typ {
			return attrs[nlaHdrLen:l], true
		}
		if nlAlign(l) >= len(attrs) {
			break
		}
		attrs = attrs[nlAlign(l):]
	}
	return nil, false
}
