//go:build windows

package disk

import (
	"errors"
	"fmt"
	"os"
	"syscall"
	"unsafe"
)

const (
	seFileObject                  = 1
	ownerSecurityInformation      = 0x00000001
	daclSecurityInformation       = 0x00000004
	protectedDaclSecurityInfo     = 0x80000000
	aclSizeInformationClass       = 2
	sddlRevision1                 = 1
	accessAllowedAceType          = 0
	accessDeniedAceType           = 1
	accessDeniedObjectAceType     = 6
	accessDeniedCallbackAceType   = 10
	accessDeniedCallbackObjAceTyp = 12
	inheritOnlyAceFlag            = 0x08
	fileAttributeReparsePoint     = 0x0400
)

var (
	modAdvapi32                  = syscall.NewLazyDLL("advapi32.dll")
	procGetNamedSecurityInfoW    = modAdvapi32.NewProc("GetNamedSecurityInfoW")
	procSetNamedSecurityInfoW    = modAdvapi32.NewProc("SetNamedSecurityInfoW")
	procGetAclInformation        = modAdvapi32.NewProc("GetAclInformation")
	procGetAce                   = modAdvapi32.NewProc("GetAce")
	procEqualSid                 = modAdvapi32.NewProc("EqualSid")
	procConvertStringSDToSDW     = modAdvapi32.NewProc("ConvertStringSecurityDescriptorToSecurityDescriptorW")
	procGetSecurityDescriptorDcl = modAdvapi32.NewProc("GetSecurityDescriptorDacl")
)

type aclSizeInformation struct {
	AceCount      uint32
	AclBytesInUse uint32
	AclBytesFree  uint32
}

type aceHeader struct {
	AceType  uint8
	AceFlags uint8
	AceSize  uint16
}

type accessAllowedAce struct {
	Header   aceHeader
	Mask     uint32
	SidStart uint32
}

func currentUserSID() (*syscall.SID, error) {
	tok, err := syscall.OpenCurrentProcessToken()
	if err != nil {
		return nil, err
	}
	defer tok.Close()
	tu, err := tok.GetTokenUser()
	if err != nil {
		return nil, err
	}
	if tu == nil || tu.User.Sid == nil {
		return nil, errors.New("无法获取当前 Windows 用户身份")
	}
	return tu.User.Sid, nil
}

func equalSID(a, b *syscall.SID) bool {
	if a == nil || b == nil {
		return false
	}
	r, _, _ := procEqualSid.Call(uintptr(unsafe.Pointer(a)), uintptr(unsafe.Pointer(b)))
	return r != 0
}

func isAllowedPrincipalSID(sid, curUser, systemSID, adminsSID, creatorOwnerSID *syscall.SID, allowCreatorOwner bool) bool {
	if equalSID(sid, curUser) || equalSID(sid, systemSID) || equalSID(sid, adminsSID) {
		return true
	}
	if allowCreatorOwner && equalSID(sid, creatorOwnerSID) {
		return true
	}
	return false
}

func checkReparsePoint(path string) error {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	attrs, err := syscall.GetFileAttributes(p)
	if err != nil {
		return err
	}
	if attrs&fileAttributeReparsePoint != 0 {
		return errors.New("拒绝符号链接或目录联接点")
	}
	return nil
}

func checkPrivateWindowsACL(path string, expectDir bool) error {
	st, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if st.Mode()&os.ModeSymlink != 0 {
		return errors.New("拒绝符号链接")
	}
	if expectDir && !st.IsDir() {
		return errors.New("目标不是有效目录")
	}
	if !expectDir && !st.Mode().IsRegular() {
		return errors.New("目标不是有效常规文件")
	}
	if err := checkReparsePoint(path); err != nil {
		return err
	}

	curUser, err := currentUserSID()
	if err != nil {
		return err
	}
	systemSID, err := syscall.StringToSid("S-1-5-18")
	if err != nil {
		return err
	}
	adminsSID, err := syscall.StringToSid("S-1-5-32-544")
	if err != nil {
		return err
	}
	creatorOwnerSID, err := syscall.StringToSid("S-1-3-0")
	if err != nil {
		return err
	}

	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	var ownerSID *syscall.SID
	var dacl uintptr
	var sd syscall.Handle
	r, _, _ := procGetNamedSecurityInfoW.Call(
		uintptr(unsafe.Pointer(p)),
		seFileObject,
		ownerSecurityInformation|daclSecurityInformation,
		uintptr(unsafe.Pointer(&ownerSID)),
		0,
		uintptr(unsafe.Pointer(&dacl)),
		0,
		uintptr(unsafe.Pointer(&sd)),
	)
	if r != 0 {
		return fmt.Errorf("无法读取 Windows 安全描述符（错误码 %d）", r)
	}
	defer syscall.LocalFree(sd)

	if !isAllowedPrincipalSID(ownerSID, curUser, systemSID, adminsSID, nil, false) {
		return errors.New("所有者不是当前用户或管理员")
	}
	if dacl == 0 {
		// NULL DACL grants Everyone full access on Windows.
		return errors.New("ACL 为空，允许任意用户访问")
	}

	var info aclSizeInformation
	ok, _, _ := procGetAclInformation.Call(
		dacl,
		uintptr(unsafe.Pointer(&info)),
		uintptr(unsafe.Sizeof(info)),
		aclSizeInformationClass,
	)
	if ok == 0 {
		return errors.New("无法解析 Windows ACL 条目")
	}

	hasAllow := false
	for i := uint32(0); i < info.AceCount; i++ {
		var ace *accessAllowedAce
		ok, _, _ := procGetAce.Call(dacl, uintptr(i), uintptr(unsafe.Pointer(&ace)))
		if ok == 0 || ace == nil {
			return errors.New("无法读取 Windows ACL 访问控制项")
		}
		switch ace.Header.AceType {
		case accessDeniedAceType, accessDeniedObjectAceType, accessDeniedCallbackAceType, accessDeniedCallbackObjAceTyp:
			// Deny ACEs only restrict permissions further.
			continue
		case accessAllowedAceType:
			if ace.Mask == 0 {
				continue
			}
			aceSID := (*syscall.SID)(unsafe.Pointer(&ace.SidStart))
			allowCreator := expectDir && (ace.Header.AceFlags&inheritOnlyAceFlag != 0)
			if !isAllowedPrincipalSID(aceSID, curUser, systemSID, adminsSID, creatorOwnerSID, allowCreator) {
				return errors.New("权限过于宽松，存在其他用户或组的访问授权")
			}
			hasAllow = true
		default:
			// Reject unknown/object/callback allow ACEs conservatively.
			return fmt.Errorf("检测到不支持的 ACL 条目类型 %d", ace.Header.AceType)
		}
	}
	if !hasAllow {
		return errors.New("ACL 未授予当前用户访问权限")
	}
	return nil
}

func applyPrivateWindowsACL(path string, isDir bool) error {
	if err := checkReparsePoint(path); err != nil {
		return err
	}
	curUser, err := currentUserSID()
	if err != nil {
		return err
	}
	userStr, err := curUser.String()
	if err != nil {
		return err
	}
	var sddl string
	if isDir {
		sddl = fmt.Sprintf("D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;FA;;;%s)", userStr)
	} else {
		sddl = fmt.Sprintf("D:P(A;;FA;;;SY)(A;;FA;;;BA)(A;;FA;;;%s)", userStr)
	}
	sddlPtr, err := syscall.UTF16PtrFromString(sddl)
	if err != nil {
		return err
	}
	var sd syscall.Handle
	ok, _, err := procConvertStringSDToSDW.Call(
		uintptr(unsafe.Pointer(sddlPtr)),
		sddlRevision1,
		uintptr(unsafe.Pointer(&sd)),
		0,
	)
	if ok == 0 {
		return fmt.Errorf("构造 Windows 安全描述符失败：%w", err)
	}
	defer syscall.LocalFree(sd)

	var present int32
	var dacl uintptr
	var defaulted int32
	ok, _, err = procGetSecurityDescriptorDcl.Call(
		uintptr(sd),
		uintptr(unsafe.Pointer(&present)),
		uintptr(unsafe.Pointer(&dacl)),
		uintptr(unsafe.Pointer(&defaulted)),
	)
	if ok == 0 || present == 0 || dacl == 0 {
		return fmt.Errorf("提取 Windows DACL 失败：%w", err)
	}

	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	r, _, _ := procSetNamedSecurityInfoW.Call(
		uintptr(unsafe.Pointer(p)),
		seFileObject,
		daclSecurityInformation|protectedDaclSecurityInfo,
		0,
		0,
		dacl,
		0,
	)
	if r != 0 {
		return fmt.Errorf("设置 Windows 私有权限失败（错误码 %d）", r)
	}
	return nil
}

// CheckPrivateDir verifies that path is an existing non-reparse directory whose NTFS
// DACL only grants access to the current user, SYSTEM, and Administrators.
func CheckPrivateDir(path string) error {
	return checkPrivateWindowsACL(path, true)
}

// CheckPrivateFile verifies that path is an existing non-reparse regular file whose NTFS
// DACL only grants access to the current user, SYSTEM, and Administrators.
func CheckPrivateFile(path string) error {
	return checkPrivateWindowsACL(path, false)
}

// EnsurePrivateDir creates path with a protected owner-only Windows DACL when absent,
// then verifies its ACL. Existing directories with loose ACLs fail rather than being masked.
func EnsurePrivateDir(path string) error {
	if _, err := os.Lstat(path); os.IsNotExist(err) {
		if err := os.MkdirAll(path, 0700); err != nil {
			return err
		}
		if err := applyPrivateWindowsACL(path, true); err != nil {
			return err
		}
	}
	return CheckPrivateDir(path)
}

// LockdownPrivateFile applies a protected owner-only Windows DACL to a newly created
// private file and verifies the resulting ACL.
func LockdownPrivateFile(path string) error {
	if err := applyPrivateWindowsACL(path, false); err != nil {
		return err
	}
	return CheckPrivateFile(path)
}
