// SPDX-License-Identifier: GPL-3.0-or-later

package update

import (
	"errors"
	"fmt"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
)

// Checking a downloaded program's Authenticode signature before running it:
// WinVerifyTrust says whether the signature is valid and trusted, and the
// signer's certificate says who signed it.

var (
	modWintrust = syscall.NewLazyDLL(platform.SysTool("wintrust.dll")) // by full path: not a KnownDLL, so a copy beside the program would be loaded first
	modCrypt32  = syscall.NewLazyDLL(platform.SysTool("crypt32.dll"))

	procWinVerifyTrust              = modWintrust.NewProc("WinVerifyTrust")
	procCryptQueryObject            = modCrypt32.NewProc("CryptQueryObject")
	procCryptMsgGetParam            = modCrypt32.NewProc("CryptMsgGetParam")
	procCryptMsgClose               = modCrypt32.NewProc("CryptMsgClose")
	procCertCloseStore              = modCrypt32.NewProc("CertCloseStore")
	procCertFindCertificateInStore  = modCrypt32.NewProc("CertFindCertificateInStore")
	procCertFreeCertificateContext  = modCrypt32.NewProc("CertFreeCertificateContext")
	procCertGetNameStringW          = modCrypt32.NewProc("CertGetNameStringW")
	wintrustActionGenericVerifyV2   = syscall.GUID{Data1: 0x00AAC56B, Data2: 0xCD44, Data3: 0x11D0, Data4: [8]byte{0x8C, 0xC2, 0x00, 0xC0, 0x4F, 0xC2, 0x95, 0xEE}}
	errNotSignedByExpectedPublisher = errors.New("it isn't signed by the expected publisher")
)

type wintrustFileInfo struct {
	Size         uint32
	FilePath     *uint16
	File         uintptr
	KnownSubject *syscall.GUID
}

type wintrustData struct {
	Size              uint32
	PolicyCallback    uintptr
	SIPClientData     uintptr
	UIChoice          uint32
	RevocationChecks  uint32
	UnionChoice       uint32
	File              *wintrustFileInfo
	StateAction       uint32
	StateData         uintptr
	URLReference      *uint16
	ProvFlags         uint32
	UIContext         uint32
	SignatureSettings uintptr
}

type cryptBlob struct {
	Size uint32
	Data *byte
}

// The start of CMSG_SIGNER_INFO: enough to find the signer's certificate.
type cmsgSignerInfo struct {
	Version      uint32
	Issuer       cryptBlob
	SerialNumber cryptBlob
}

// The start of CERT_INFO, as CertFindCertificateInStore reads it for
// CERT_FIND_SUBJECT_CERT (serial number and issuer).
type certInfo struct {
	Version            uint32
	SerialNumber       cryptBlob
	SignatureAlgorithm struct {
		ObjID      *byte
		Parameters cryptBlob
	}
	Issuer cryptBlob
	_      [144]byte // the rest of CERT_INFO (208 bytes in all on 64-bit Windows), unused
}

// ReleasePublisher is the publisher name on the code-signing certificate that
// DropTrace's releases are signed with. Empty until code signing is set up
// (docs/SIGNING.md); once it's filled in, install-update refuses an MSI that
// isn't signed by it, on top of the SHA256SUMS check.
const ReleasePublisher = ""

// VerifySignedBy checks that a file has a valid, trusted Authenticode
// signature from the named publisher (the certificate's display name, e.g.
// "Microsoft Corporation").
func VerifySignedBy(path, publisher string) error {
	file := &wintrustFileInfo{FilePath: platform.U16(path)}
	file.Size = uint32(unsafe.Sizeof(*file))
	data := &wintrustData{UIChoice: 2 /* WTD_UI_NONE */, UnionChoice: 1 /* WTD_CHOICE_FILE */, File: file, StateAction: 1 /* WTD_STATEACTION_VERIFY */}
	data.Size = uint32(unsafe.Sizeof(*data))
	r, _, _ := procWinVerifyTrust.Call(^uintptr(0), uintptr(unsafe.Pointer(&wintrustActionGenericVerifyV2)), uintptr(unsafe.Pointer(data)))
	data.StateAction = 2 // WTD_STATEACTION_CLOSE
	procWinVerifyTrust.Call(^uintptr(0), uintptr(unsafe.Pointer(&wintrustActionGenericVerifyV2)), uintptr(unsafe.Pointer(data)))
	if r != 0 {
		return fmt.Errorf("its signature isn't valid (0x%08X)", uint32(r)) // #nosec G115 -- an HRESULT, 32 bits by the API, shown as hex
	}
	name, err := signerName(path)
	if err != nil {
		return err
	}
	if !strings.EqualFold(name, publisher) {
		return fmt.Errorf("%w (signed by %q)", errNotSignedByExpectedPublisher, name)
	}
	return nil
}

// signerName is the display name on the first signer's certificate.
func signerName(path string) (string, error) {
	const (
		certQueryObjectFile        = 1
		certQueryContentPKCS7Embed = 1 << 10
		certQueryFormatBinary      = 1 << 1
		cmsgSignerInfoParam        = 6
		encoding                   = 0x00010001 // X509_ASN_ENCODING | PKCS_7_ASN_ENCODING
		certFindSubjectCert        = 11 << 16
		certNameSimpleDisplayType  = 4
	)
	var store, msg uintptr
	if r, _, err := procCryptQueryObject.Call(certQueryObjectFile, uintptr(unsafe.Pointer(platform.U16(path))), certQueryContentPKCS7Embed, certQueryFormatBinary, 0, 0, 0, 0, uintptr(unsafe.Pointer(&store)), uintptr(unsafe.Pointer(&msg)), 0); r == 0 {
		return "", fmt.Errorf("reading its signature: %v", err)
	}
	defer procCertCloseStore.Call(store, 0)
	defer procCryptMsgClose.Call(msg)
	var size uint32
	if r, _, err := procCryptMsgGetParam.Call(msg, cmsgSignerInfoParam, 0, 0, uintptr(unsafe.Pointer(&size))); r == 0 || size < uint32(unsafe.Sizeof(cmsgSignerInfo{})) {
		return "", fmt.Errorf("reading its signer: %v", err)
	}
	buf := make([]uint64, (size+7)/8) // 8-byte aligned for the structure
	if r, _, err := procCryptMsgGetParam.Call(msg, cmsgSignerInfoParam, 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size))); r == 0 {
		return "", fmt.Errorf("reading its signer: %v", err)
	}
	si := (*cmsgSignerInfo)(unsafe.Pointer(&buf[0]))
	var ci certInfo
	ci.Issuer, ci.SerialNumber = si.Issuer, si.SerialNumber
	cert, _, err := procCertFindCertificateInStore.Call(store, encoding, 0, certFindSubjectCert, uintptr(unsafe.Pointer(&ci)), 0)
	runtime.KeepAlive(buf)
	if cert == 0 {
		return "", fmt.Errorf("finding its signer's certificate: %v", err)
	}
	defer procCertFreeCertificateContext.Call(cert)
	name := make([]uint16, 256)
	n, _, _ := procCertGetNameStringW.Call(cert, certNameSimpleDisplayType, 0, 0, uintptr(unsafe.Pointer(&name[0])), uintptr(len(name)))
	if n <= 1 {
		return "", errors.New("its signer's certificate has no name")
	}
	return syscall.UTF16ToString(name), nil
}
