package codecenter

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	settingpkg "github.com/QuantumNous/new-api/setting"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

const registrationCodeRequiredOption = "RegistrationCodeRequired"

func registrationCodeRequired() bool {
	common.OptionMapRWMutex.RLock()
	value := strings.TrimSpace(common.OptionMap[registrationCodeRequiredOption])
	common.OptionMapRWMutex.RUnlock()
	return strings.EqualFold(value, "true")
}

func HandleRegistrationCodeRequired(c *gin.Context) {
	common.ApiSuccess(c, gin.H{"registration_code_required": registrationCodeRequired()})
}

type registrationCodeRequiredPayload struct {
	RegistrationCodeRequired *bool `json:"registration_code_required"`
	Required                 *bool `json:"required"`
}

func HandleUpdateRegistrationCodeRequired(c *gin.Context) {
	payload := &registrationCodeRequiredPayload{}
	if err := common.DecodeJson(c.Request.Body, payload); err != nil {
		common.ApiError(c, err)
		return
	}
	value := payload.RegistrationCodeRequired
	if value == nil {
		value = payload.Required
	}
	if value == nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	if err := model.UpdateOption(registrationCodeRequiredOption, strconv.FormatBool(*value)); err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"registration_code_required": *value})
}

func restoreRequestBody(c *gin.Context, body []byte) {
	c.Request.Body = io.NopCloser(bytes.NewReader(body))
}

func HandleRegisterGate(c *gin.Context) bool {
	required := registrationCodeRequired()
	storage, err := common.GetBodyStorage(c)
	if err != nil {
		if required {
			common.ApiError(c, err)
			return true
		}
		return false
	}
	body, err := storage.Bytes()
	if err != nil {
		if required {
			common.ApiError(c, err)
			return true
		}
		return false
	}
	var user model.User
	if err := common.Unmarshal(body, &user); err != nil {
		restoreRequestBody(c, body)
		if required {
			common.ApiErrorT(c, "Invalid parameters")
			return true
		}
		return false
	}
	var codePayload struct {
		RegistrationCode string `json:"registration_code"`
	}
	_ = common.Unmarshal(body, &codePayload)
	registrationCode := strings.TrimSpace(codePayload.RegistrationCode)
	if registrationCode == "" && !required {
		restoreRequestBody(c, body)
		return false
	}
	if !common.RegisterEnabled {
		common.ApiError(c, common.NewMessage("New user registration has been disabled by administrator"))
		return true
	}
	if !common.PasswordRegisterEnabled {
		common.ApiError(c, common.NewMessage("Password registration has been disabled by administrator, please use third-party account verification"))
		return true
	}
	if registrationCode == "" {
		common.ApiErrorT(c, "Registration code is required")
		return true
	}
	user.Username = strings.TrimSpace(user.Username)
	user.Email = model.NormalizeEmail(user.Email)
	if user.Username == "" {
		common.ApiErrorT(c, "Invalid parameters")
		return true
	}
	if err := common.Validate.Struct(&user); err != nil {
		common.ApiErrorT(c, "Invalid input {{error}}", map[string]any{"error": err.Error()})
		return true
	}
	requireEmail := common.EmailVerificationEnabled
	verifiedEmail := ""
	if requireEmail {
		if user.Email == "" || user.VerificationCode == "" {
			common.ApiErrorT(c, "Email verification is enabled, please enter email address and verification code")
			return true
		}
		if !common.VerifyCodeWithKey(user.Email, user.VerificationCode, common.EmailVerificationPurpose) {
			common.ApiErrorT(c, "Verification code is incorrect or has expired")
			return true
		}
		if err := model.EnsureEmailAvailable(user.Email, 0); err != nil {
			if errors.Is(err, model.ErrEmailAlreadyTaken) {
				common.ApiErrorT(c, "Email address is already in use")
				return true
			}
			common.ApiErrorT(c, "Database error, please contact the administrator")
			return true
		}
		verifiedEmail = user.Email
	}
	exist, err := model.CheckUserExistOrDeleted(user.Username, verifiedEmail)
	if err != nil {
		common.ApiErrorT(c, "Database error, please contact the administrator")
		common.SysLog(common.LogText("CheckUserExistOrDeleted error: %v", err))
		return true
	}
	if exist {
		common.ApiErrorT(c, "Username already exists or has been deleted")
		return true
	}
	if _, err := ValidateRegistrationCode(registrationCode); err != nil {
		common.ApiError(c, err)
		return true
	}
	if err := CheckIPAlreadyUsedRegistrationCodeTx(model.DB, c.ClientIP()); err != nil {
		common.ApiError(c, err)
		return true
	}
	if requireEmail && !common.ConsumeCodeWithKey(verifiedEmail, user.VerificationCode, common.EmailVerificationPurpose) {
		common.ApiErrorT(c, "Verification code is incorrect or has expired")
		return true
	}
	affCode := user.AffCode
	inviterId, _ := model.GetUserIdByAffCode(affCode)
	cleanUser := model.User{
		Username:    user.Username,
		Password:    user.Password,
		DisplayName: user.Username,
		InviterId:   inviterId,
		Role:        common.RoleCommonUser,
	}
	if requireEmail {
		cleanUser.Email = user.Email
	}
	err = model.DB.Transaction(func(tx *gorm.DB) error {
		registrationCodeRow, err := ValidateRegistrationCodeTx(tx, registrationCode)
		if err != nil {
			return err
		}
		if err := CheckIPAlreadyUsedRegistrationCodeTx(tx, c.ClientIP()); err != nil {
			return err
		}
		if err := cleanUser.InsertWithTx(tx, inviterId); err != nil {
			return err
		}
		if constant.GenerateDefaultToken {
			key, err := common.GenerateKey()
			if err != nil {
				return err
			}
			token := model.Token{
				UserId:              cleanUser.Id,
				Name:                i18n.T(c, i18n.MsgUserDefaultTokenName, map[string]any{"Username": cleanUser.Username}),
				Key:                 key,
				CreatedTime:         common.GetTimestamp(),
				AccessedTime:        common.GetTimestamp(),
				ExpiredTime:         -1,
				RemainQuota:         500000,
				UnlimitedQuota:      true,
				ModelLimitsEnabled:  false,
				AllowUserQuotaQuery: true,
			}
			if settingpkg.DefaultUseAutoGroup {
				token.Group = "auto"
			}
			if err := tx.Create(&token).Error; err != nil {
				return err
			}
		}
		return registrationCodeRow.ConsumeForUserTx(tx, cleanUser.Id, c.ClientIP(), "register")
	})
	if err != nil {
		if errors.Is(err, model.ErrEmailAlreadyTaken) {
			common.ApiErrorT(c, "Email address is already in use")
			return true
		}
		common.ApiError(c, err)
		return true
	}
	cleanUser.FinishInsert(inviterId)
	c.JSON(http.StatusOK, gin.H{"success": true, "message": ""})
	return true
}
