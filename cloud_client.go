package gobalena

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"mime"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

const (
	// See <https://docs.balena.io/reference/hardware/devices/>.
	DeviceTypeAMD64       DeviceType = "generic-amd64"
	DeviceTypeGeneric     DeviceType = "genericx86-64-ext"
	DeviceTypeSurfaceGo   DeviceType = "surface-go"
	DeviceTypeSurfacePro6 DeviceType = "surface-pro-6"

	DeviceQuerySelector = "$select=id,uuid,ip_address,mac_address,public_address,device_name,os_version,os_variant,supervisor_version,is_online,last_connectivity_event,is_web_accessible,latitude,longitude,location,created_at,overall_status"
	// See <https://docs.balena.io/reference/api/resources/device/>.
	DeviceDetailsQuerySelector    = "$expand=is_running__release($expand=is_created_by__user($select=id,username,created_at),release_tag($select=tag_key,value,id)),should_be_running__release($expand=is_created_by__user($select=id,username,created_at),release_tag($select=tag_key,value,id)),belongs_to__application($select=id,app_name),is_of__device_type($select=slug,name)"
	FleetReleasesQuerySelect      = "$expand=is_created_by__user($select=id,username,created_at),is_running_on__device/$count,release_tag($select=tag_key,value,id)"
	OrderByCreatedAtQuerySelector = "$orderby=created_at%20desc"
)

type CloudClient interface {
	GetDevice(ctx context.Context, balenaDeviceUUID string) (*Device, error)
	GetDeviceDetails(ctx context.Context, balenaDeviceUUID string) (*Device, error)
	GetDevicesDetails(ctx context.Context, balenaDeviceUUIDs []string) ([]Device, error)
	GetDeviceID(ctx context.Context, balenaDeviceUUID string) (int, error)
	GetFleet(ctx context.Context, name string) (*Fleet, error)
	RegisterDevice(ctx context.Context, balenaDeviceUUID, fleetName string, deviceType DeviceType) error
	DeleteDevice(ctx context.Context, balenaDeviceUUID string) error
	Purge(ctx context.Context, balenaDeviceUUID string, force bool) error

	CreateDeviceEnvVar(ctx context.Context, balenaDeviceUUID, key string, value string) error
	GetDeviceEnvVars(ctx context.Context, balenaDeviceUUID string) ([]DeviceEnvVar, error)
	GetDeviceEnvVarID(ctx context.Context, balenaDeviceID int, key string) (int, error)
	UpdateDeviceEnvVar(ctx context.Context, balenaDeviceID, envVarID int, value string) error
	DeleteDeviceEnvVar(ctx context.Context, balenaDeviceID, envVarID int) error

	GetFleetEnvVars(ctx context.Context, name string) ([]FleetEnvVar, error)
	GetServiceEnvVars(ctx context.Context, fleetName string) ([]ServiceEnvVar, error)
	GetDeviceServiceInstallIDs(ctx context.Context, balenaDeviceUUID string) ([]DeviceServiceInstall, error)

	CreateDeviceServiceEnvVar(ctx context.Context, balenaDeviceUUID, name string, serviceInstallID int, value string) error
	GetDeviceServiceEnvVars(ctx context.Context, balenaDeviceUUID string) ([]DeviceServiceEnvVar, error)
	UpdateDeviceServiceEnvVar(ctx context.Context, balenaDeviceID, envVarID int, value string) error
	ForceApply(ctx context.Context, balenaDeviceUUID string) error
	RestartAllServices(ctx context.Context, balenaDeviceUUID string, force bool) error

	DeleteDeviceServiceEnvVar(ctx context.Context, balenaDeviceID, envVarID int) error

	SetDeviceName(ctx context.Context, balenaDeviceUUID, name string) error
	DownloadOS(ctx context.Context, writer io.Writer, fleet string, deviceType DeviceType, version string, keyExpiry time.Time, headerSetter HeaderSetter) (string, error)
	MoveDeviceToFleet(ctx context.Context, balenaDeviceUUID, fleetName string) error
	EnablePublicDeviceURL(ctx context.Context, balenaDeviceUUID string) error
	HostLogin(token string) error
	GetFleetReleases(ctx context.Context, name string) ([]Release, error)
	PinDeviceToRelease(ctx context.Context, balenaDeviceUUID string, releaseID int) error
}

type cloudClient struct {
	httpClient *SturdyClient
}

func NewCloudClient(apiKey, endpoint string) CloudClient {
	return &cloudClient{
		httpClient: NewSturdyHTTPClient().
			SetBaseURL(endpoint).
			SetHeader("Authorization", "Bearer "+apiKey),
	}
}

func (b *cloudClient) GetDevice(
	ctx context.Context,
	balenaDeviceUUID string,
) (*Device, error) {
	response, err := b.httpClient.R().
		SetContext(ctx).
		SetResult(Response[Device]{}).
		Get("/v6/device(uuid='" + balenaDeviceUUID + "')?" + DeviceQuerySelector)
	if err != nil {
		return nil, fmt.Errorf("failed performing request to get device(%s) details: %w", balenaDeviceUUID, err)
	}

	if response.IsError() {
		return nil, fmt.Errorf("error getting device(%s) details: %s", balenaDeviceUUID, response.Body())
	}

	balenaResult := response.Result().(*Response[Device])
	if len(balenaResult.D) == 0 {
		return nil, ErrResourceNotFound
	}

	if len(balenaResult.D) > 1 {
		return nil, ErrExpectedOneResult
	}

	return &balenaResult.D[0], nil
}

func (b *cloudClient) GetDeviceEnvVarID(
	ctx context.Context,
	balenaDeviceID int,
	key string,
) (int, error) {
	response, err := b.httpClient.R().
		SetContext(ctx).
		SetResult(Response[DeviceEnvVar]{}).
		Get("/v6/device_environment_variable?$filter=device%20eq%20" + strconv.Itoa(balenaDeviceID))
	if err != nil {
		return 0, fmt.Errorf("error getting device env var id for key(%s) on device(%d): %w", key, balenaDeviceID, err)
	}

	if response.IsError() {
		return 0, fmt.Errorf("error getting device env var id for key(%s) on device(%d): response error: %s", key, balenaDeviceID, response.Body())
	}

	balenaResult := response.Result().(*Response[DeviceEnvVar])
	for _, envVar := range balenaResult.D {
		if envVar.Name == key {
			return envVar.ID, nil
		}
	}

	return 0, ErrEnvVarNotFound
}

func (b *cloudClient) UpdateDeviceEnvVar(
	ctx context.Context,
	balenaDeviceID, envVarID int,
	value string,
) error {
	var data = strings.NewReader(`{"value": "` + value + `"}`)
	response, err := b.httpClient.R().
		SetContext(ctx).
		SetBody(data).
		Patch("/v6/device_environment_variable(" + strconv.Itoa(envVarID) + ")?$filter=device%20eq%20" + strconv.Itoa(balenaDeviceID))
	if err != nil {
		return fmt.Errorf("failed performing request to update device(%d) env var(%d): %w", balenaDeviceID, envVarID, err)
	}

	if response.IsError() {
		return fmt.Errorf("error updating device(%d) env var(%d): %s", balenaDeviceID, envVarID, response.Body())
	}

	return nil
}

func (b *cloudClient) GetDeviceDetails(
	ctx context.Context,
	balenaDeviceUUID string,
) (*Device, error) {
	if !IsValidBalenaDeviceUUID(balenaDeviceUUID) {
		return nil, ErrInvalidBalenaDeviceUUID
	}

	response, err := b.httpClient.R().
		SetContext(ctx).
		SetResult(Response[Device]{}).
		Get("/v6/device(uuid='" + balenaDeviceUUID + "')?" + DeviceDetailsQuerySelector + "&" + DeviceQuerySelector)
	if err != nil {
		return nil, fmt.Errorf("failed performing request to get device(%s) details: %w", balenaDeviceUUID, err)
	}

	if response.IsError() {
		return nil, fmt.Errorf("error getting device(%s) details: %s", balenaDeviceUUID, response.Body())
	}

	balenaResult := response.Result().(*Response[Device])
	if len(balenaResult.D) == 0 {
		return nil, ErrResourceNotFound
	}

	if len(balenaResult.D) > 1 {
		return nil, ErrExpectedOneResult
	}

	return &balenaResult.D[0], nil
}

func (b *cloudClient) GetDevicesDetails(
	ctx context.Context,
	balenaDeviceUUIDs []string,
) ([]Device, error) {
	filter := ""
	for i, uuid := range balenaDeviceUUIDs {
		if !IsValidBalenaDeviceUUID(uuid) {
			return nil, ErrInvalidBalenaDeviceUUID
		}

		filter += "'" + uuid + "'"
		if i < len(balenaDeviceUUIDs)-1 {
			filter += ","
		}
	}

	response, err := b.httpClient.R().
		SetContext(ctx).
		SetResult(Response[Device]{}).
		Get("/v6/device?$filter=uuid%20in(" + filter + ")&" + DeviceDetailsQuerySelector + "&" + DeviceQuerySelector)
	if err != nil {
		return nil, fmt.Errorf("failed performing request to get devices(%s) details: %w", balenaDeviceUUIDs, err)
	}

	if response.IsError() {
		return nil, fmt.Errorf("error getting devices(%s) details: status code(%d) %s", balenaDeviceUUIDs, response.StatusCode(), response.Body())
	}

	balenaResult := response.Result().(*Response[Device])
	if len(balenaResult.D) == 0 {
		return nil, ErrResourceNotFound
	}

	return balenaResult.D, nil
}

func (b *cloudClient) GetDeviceID(
	ctx context.Context,
	balenaDeviceUUID string,
) (int, error) {
	if !IsValidBalenaDeviceUUID(balenaDeviceUUID) {
		return 0, ErrInvalidBalenaDeviceUUID
	}

	response, err := b.httpClient.R().
		SetContext(ctx).
		SetResult(Response[DeviceID]{}).
		Get("/v6/device(uuid='" + balenaDeviceUUID + "')?$select=id")
	if err != nil {
		return 0, fmt.Errorf("failed performing request to get device(%s) ID: %w", balenaDeviceUUID, err)
	}

	if response.IsError() {
		return 0, fmt.Errorf("error getting device(%s) ID: %s", balenaDeviceUUID, response.Body())
	}

	balenaResult := response.Result().(*Response[DeviceID])
	if len(balenaResult.D) == 0 {
		return 0, ErrResourceNotFound
	}

	if len(balenaResult.D) > 1 {
		return 0, ErrExpectedOneResult
	}

	return balenaResult.D[0].ID, nil
}

func (b *cloudClient) GetFleet(ctx context.Context, name string) (*Fleet, error) {
	response, err := b.httpClient.R().
		SetContext(ctx).
		SetResult(Response[Fleet]{}).
		Get("/v6/application?$filter=app_name%20eq%20'" + name + "'")
	if err != nil {
		return nil, fmt.Errorf("failed performing request to get fleet(%s): %w", name, err)
	}

	if response.IsError() {
		return nil, fmt.Errorf("error getting fleet(%s): %s", name, response.Body())
	}

	balenaResult := response.Result().(*Response[Fleet])
	if len(balenaResult.D) == 0 {
		return nil, ErrResourceNotFound
	}

	if len(balenaResult.D) > 1 {
		return nil, ErrExpectedOneResult
	}

	return &balenaResult.D[0], nil
}

func (b *cloudClient) RegisterDevice(
	ctx context.Context,
	balenaDeviceUUID, fleetName string,
	deviceType DeviceType,
) error {
	fleet, err := b.GetFleet(ctx, fleetName)
	if err != nil {
		return fmt.Errorf("failed getting fleet(%s): %w", fleetName, err)
	}

	response, err := b.httpClient.R().
		SetContext(ctx).
		SetBody(map[string]interface{}{
			"application": fleet.ID,
			"uuid":        balenaDeviceUUID,
			"device_type": string(deviceType),
		}).
		Post("/device/register")
	if err != nil {
		return fmt.Errorf("failed performing request to register device(%s) request: %w", balenaDeviceUUID, err)
	}

	if response.IsError() {
		return fmt.Errorf("error while registering device: %s", response.Body())
	}

	return nil
}

func (b *cloudClient) DeleteDevice(
	ctx context.Context,
	balenaDeviceUUID string,
) error {
	if !IsValidBalenaDeviceUUID(balenaDeviceUUID) {
		return ErrInvalidBalenaDeviceUUID
	}

	id, err := b.GetDeviceID(ctx, balenaDeviceUUID)
	if err != nil {
		return fmt.Errorf("failed getting device(%s) ID: %w", balenaDeviceUUID, err)
	}

	response, err := b.httpClient.R().Delete("/v6/device(" + strconv.Itoa(id) + ")")
	if err != nil {
		return fmt.Errorf("failed performing request to delete device(%s): %w", balenaDeviceUUID, err)
	}

	if response.IsError() {
		return fmt.Errorf("error deleting device(%s): %s", balenaDeviceUUID, response.Body())
	}

	return nil
}

func (b *cloudClient) GetDeviceEnvVars(
	ctx context.Context,
	balenaDeviceUUID string,
) ([]DeviceEnvVar, error) {
	if !IsValidBalenaDeviceUUID(balenaDeviceUUID) {
		return nil, ErrInvalidBalenaDeviceUUID
	}

	id, err := b.GetDeviceID(ctx, balenaDeviceUUID)
	if err != nil {
		return nil, fmt.Errorf("failed getting device(%s) ID: %w", balenaDeviceUUID, err)
	}

	response, err := b.httpClient.R().
		SetContext(ctx).
		SetResult(Response[DeviceEnvVar]{}).
		Get("/v6/device_environment_variable?$filter=device%20eq%20" + strconv.Itoa(id))
	if err != nil {
		return nil, fmt.Errorf("failed performing request for getting device(%s) env vars: %w", balenaDeviceUUID, err)
	}

	if response.IsError() {
		return nil, fmt.Errorf("error getting device(%s) env vars: %s", balenaDeviceUUID, response.Body())
	}

	return response.Result().(*Response[DeviceEnvVar]).D, nil
}

func (b *cloudClient) CreateDeviceEnvVar(
	ctx context.Context, balenaDeviceUUID, key string, value string,
) error {
	if !IsValidBalenaDeviceUUID(balenaDeviceUUID) {
		return ErrInvalidBalenaDeviceUUID
	}

	id, err := b.GetDeviceID(ctx, balenaDeviceUUID)
	if err != nil {
		return fmt.Errorf("failed getting device(%s) ID: %w", balenaDeviceUUID, err)
	}

	response, err := b.httpClient.R().
		SetContext(ctx).
		SetBody(map[string]interface{}{
			"device": id,
			"name":   key,
			"value":  value,
		}).
		Post("/v6/device_environment_variable")
	if err != nil {
		return fmt.Errorf("failed performing request to create device(%s) env var(%s): %w", balenaDeviceUUID, key, err)
	}

	if response.IsError() {
		return fmt.Errorf("error creating device(%s) env var(%s): %s", balenaDeviceUUID, key, response.Body())
	}

	return nil
}

func (b *cloudClient) DeleteDeviceEnvVar(
	ctx context.Context, balenaDeviceID, envVarID int,
) error {
	response, err := b.httpClient.R().
		SetContext(ctx).
		Delete("/v6/device_environment_variable(" + strconv.Itoa(envVarID) + ")?$filter=device%20eq%20" + strconv.Itoa(balenaDeviceID))
	if err != nil {
		return fmt.Errorf("failed performing request to delete device(%d) env var(%d): %w", balenaDeviceID, envVarID, err)
	}

	if response.IsError() {
		return fmt.Errorf("error deleting device(%d) env var(%d): %s", balenaDeviceID, envVarID, response.Body())
	}

	return nil
}

func (b *cloudClient) GetFleetEnvVars(
	ctx context.Context,
	name string,
) ([]FleetEnvVar, error) {
	if name == "" {
		return nil, fmt.Errorf("fleet name is required")
	}

	fleet, err := b.GetFleet(ctx, name)
	if err != nil {
		return nil, err
	}

	response, err := b.httpClient.R().
		SetContext(ctx).
		SetResult(Response[FleetEnvVar]{}).
		Get("/v6/application_environment_variable?$filter=application%20eq%20" + strconv.Itoa(fleet.ID))
	if err != nil {
		return nil, fmt.Errorf("failed performing request for getting fleet(%s) env vars: %w", name, err)
	}

	if response.IsError() {
		return nil, fmt.Errorf("error getting fleet(%s) env vars: %s", name, response.Body())
	}

	return response.Result().(*Response[FleetEnvVar]).D, nil
}

func (b *cloudClient) GetServiceEnvVars(
	ctx context.Context,
	fleetName string,
) ([]ServiceEnvVar, error) {
	if fleetName == "" {
		return nil, fmt.Errorf("fleet name is required")
	}

	fleet, err := b.GetFleet(ctx, fleetName)
	if err != nil {
		return nil, err
	}

	response, err := b.httpClient.R().
		SetContext(ctx).
		SetResult(Response[ServiceEnvVar]{}).
		Get("/v6/service_environment_variable?$filter=service/any(s:s/application%20eq%20" + strconv.Itoa(fleet.ID) + ")" + "&$select=id,name,value&$expand=service($select=id,service_name)")
	if err != nil {
		return nil, fmt.Errorf("failed performing request for getting service fleet(%s) env vars: %w", fleetName, err)
	}

	if response.IsError() {
		return nil, fmt.Errorf("error getting service fleet(%s) env vars: %s", fleetName, response.Body())
	}

	return response.Result().(*Response[ServiceEnvVar]).D, nil
}

func (b *cloudClient) GetDeviceServiceInstallIDs(
	ctx context.Context,
	balenaDeviceUUID string,
) ([]DeviceServiceInstall, error) {

	response, err := b.httpClient.R().
		SetContext(ctx).
		SetResult(Response[ServiceInstallResp]{}).
		Get("/v7/service_install?$filter=device/uuid%20eq%20'" + balenaDeviceUUID + "'&$expand=installs__service($select=*)")
	if err != nil {
		return nil, fmt.Errorf("failed performing request for getting device(%s) service install IDs: %w", balenaDeviceUUID, err)
	}

	if response.IsError() {
		return nil, fmt.Errorf("error getting device service install IDs for device (%s): %s", balenaDeviceUUID, response.Body())
	}

	balenaResult, ok := response.Result().(*Response[ServiceInstallResp])
	if !ok {
		return nil, fmt.Errorf("failed to cast response to ServiceInstall")
	}

	services := make([]DeviceServiceInstall, 0)
	for _, serviceInstall := range balenaResult.D {
		for _, installService := range serviceInstall.InstallsService {
			services = append(services, DeviceServiceInstall{
				ServiceInstallID: serviceInstall.ServiceInstallID,
				ServiceName:      installService.ServiceName,
			})
		}
	}

	return services, nil
}

func (b *cloudClient) CreateDeviceServiceEnvVar(
	ctx context.Context, balenaDeviceUUID, name string, serviceInstallID int, value string,
) error {
	if !IsValidBalenaDeviceUUID(balenaDeviceUUID) {
		return ErrInvalidBalenaDeviceUUID
	}

	response, err := b.httpClient.R().
		SetContext(ctx).
		SetBody(map[string]interface{}{
			"service_install": serviceInstallID,
			"name":            name,
			"value":           value,
		}).
		Post("/v6/device_service_environment_variable")
	if err != nil {
		return fmt.Errorf("failed performing request to create device service env var for device (%s) with name (%s): %w", balenaDeviceUUID, name, err)
	}

	if response.IsError() {
		return fmt.Errorf("error creating device service env var for device (%s) with name (%s): %s", balenaDeviceUUID, name, response.Body())
	}

	return nil
}

func (b *cloudClient) GetDeviceServiceEnvVars(
	ctx context.Context,
	balenaDeviceUUID string,
) ([]DeviceServiceEnvVar, error) {
	if !IsValidBalenaDeviceUUID(balenaDeviceUUID) {
		return nil, ErrInvalidBalenaDeviceUUID
	}

	id, err := b.GetDeviceID(ctx, balenaDeviceUUID)
	if err != nil {
		return nil, fmt.Errorf("failed getting device(%s) ID: %w", balenaDeviceUUID, err)
	}

	response, err := b.httpClient.R().
		SetContext(ctx).
		SetResult(Response[DeviceServiceEnvVar]{}).
		Get("/v6/device_service_environment_variable?$filter=service_install/any(si:si/device%20eq%20" + strconv.Itoa(id) + ")" + "&$select=id,name,value&$expand=service_install($select=id;$expand=installs__service($select=id,service_name))")
	if err != nil {
		return nil, fmt.Errorf("failed performing request for getting device(%s) service fleet env vars: %w", balenaDeviceUUID, err)
	}

	if response.IsError() {
		return nil, fmt.Errorf("error getting device(%s) service fleet env vars: %s", balenaDeviceUUID, response.Body())
	}

	balenaResult := response.Result().(*Response[DeviceServiceEnvVar])
	return balenaResult.D, nil
}

func (b *cloudClient) UpdateDeviceServiceEnvVar(
	ctx context.Context, balenaDeviceID, envVarID int, value string,
) error {

	response, err := b.httpClient.R().
		SetContext(ctx).
		SetBody(map[string]interface{}{
			"id":    envVarID,
			"value": value,
		}).
		Patch("/v6/device_service_environment_variable(" + strconv.Itoa(envVarID) + ")?$filter=service_install/any(si:si/device%20eq%20" + strconv.Itoa(balenaDeviceID) + ")")
	if err != nil {
		return fmt.Errorf("failed performing request to update device(%d) service env var(%d): %w", balenaDeviceID, envVarID, err)
	}

	if response.IsError() {
		return fmt.Errorf("error updating device(%d) service env var(%d): %s", balenaDeviceID, envVarID, response.Body())
	}

	return nil
}

// ForceApply asks the supervisor to apply the device's target state immediately, overriding any
// update lockfile the device holds.
//
// The supervisor proxy reads the payload from "data" and ignores unknown keys without erroring, so
// nesting "force" under any other key silently downgrades this to a non-forced update that still
// honours update locks - while the proxy keeps returning 200. Keep this consistent with the "data"
// key used by RestartAllServices and Purge.
func (b *cloudClient) ForceApply(
	ctx context.Context,
	balenaDeviceUUID string,
) error {
	response, err := b.httpClient.R().
		SetContext(ctx).
		SetBody(map[string]interface{}{
			"uuid":   balenaDeviceUUID,
			"method": "POST",
			"data":   map[string]interface{}{"force": true},
		}).
		Post("/supervisor/v1/update")
	if err != nil {
		return fmt.Errorf("error force updating device(%s): request failed: %w", balenaDeviceUUID, err)
	}

	if response.IsError() {
		return fmt.Errorf("error force updating device(%s): request returned error: %s", balenaDeviceUUID, response.Body())
	}

	return nil
}

func (b *cloudClient) RestartAllServices(
	ctx context.Context,
	balenaDeviceUUID string,
	force bool,
) error {
	if !IsValidBalenaDeviceUUID(balenaDeviceUUID) {
		return ErrInvalidBalenaDeviceUUID
	}

	dev, err := b.GetDeviceDetails(ctx, balenaDeviceUUID)
	if err != nil {
		return fmt.Errorf("failed getting device(%s) details: %w", balenaDeviceUUID, err)
	}

	if len(dev.BelongsToApplication) == 0 {
		return fmt.Errorf("device(%s) has no belongs_to__application returned from API", balenaDeviceUUID)
	}

	// This is the fleet id
	fleetID := dev.BelongsToApplication[0].ID

	body := map[string]interface{}{
		"uuid": balenaDeviceUUID,
	}
	if force {
		body["data"] = map[string]interface{}{"force": true}
	}

	response, err := b.httpClient.R().
		SetContext(ctx).
		SetBody(body).
		Post(fmt.Sprintf("/supervisor/v2/applications/%d/restart", fleetID))
	if err != nil {
		return fmt.Errorf("error restarting all services on device(%s): request failed: %w", balenaDeviceUUID, err)
	}

	if response.IsError() {
		return fmt.Errorf("error restarting all services on device(%s): %s", balenaDeviceUUID, response.Body())
	}

	return nil
}

func (b *cloudClient) DeleteDeviceServiceEnvVar(
	ctx context.Context, balenaDeviceID, envVarID int,
) error {
	response, err := b.httpClient.R().
		SetContext(ctx).
		Delete("/v6/device_service_environment_variable(" + strconv.Itoa(envVarID) + ")?$filter=service_install/any(si:si/device%20eq%20" +
			strconv.Itoa(balenaDeviceID) + ")")

	if err != nil {
		return fmt.Errorf("failed performing request to delete device(%d) service env var(%d): %w", balenaDeviceID, envVarID, err)
	}

	if response.IsError() {
		return fmt.Errorf("error deleting device(%d) service env var(%d): %s", balenaDeviceID, envVarID, response.Body())
	}

	return nil
}

func (b *cloudClient) SetDeviceName(ctx context.Context, balenaDeviceUUID, name string) error {
	if !IsValidBalenaDeviceUUID(balenaDeviceUUID) {
		return ErrInvalidBalenaDeviceUUID
	}

	id, err := b.GetDeviceID(ctx, balenaDeviceUUID)
	if err != nil {
		return fmt.Errorf("failed getting device(%s) ID: %w", balenaDeviceUUID, err)
	}

	response, err := b.httpClient.R().
		SetContext(ctx).
		SetBody(map[string]interface{}{
			"device_name": name,
		}).
		Patch("/v6/device(" + strconv.Itoa(id) + ")")
	if err != nil {
		return fmt.Errorf("failed performing request to set device(%s) name(%s): %w", balenaDeviceUUID, name, err)
	}

	if response.IsError() {
		return fmt.Errorf("error setting device(%s) name(%s): %s", balenaDeviceUUID, name, response.Body())
	}

	return nil
}

type HeaderSetter interface {
	SetHeader(key, value string)
}

// maxErrorBodyBytes caps how much of a failed download's response reaches the error message.
// resty's own SetResponseBodyLimit is not enforced when DoNotParseResponse is set, so bound it here.
const maxErrorBodyBytes = 4096

// errorBodyTruncated marks a message whose body was cut, so a partial body never reads as a whole one.
const errorBodyTruncated = " (truncated)"

// readErrorBody reads a failed response's body for an error message, and reports whether it was cut.
//
// It reads one byte past the cap and returns at most the cap. That extra byte is the only way to
// tell a body that fits from one that was cut, and it never reaches the caller.
func readErrorBody(r io.Reader) ([]byte, bool, error) {
	body, err := io.ReadAll(io.LimitReader(r, maxErrorBodyBytes+1))
	if err != nil {
		return nil, false, err
	}

	if len(body) > maxErrorBodyBytes {
		return body[:maxErrorBodyBytes], true, nil
	}

	return body, false, nil
}

// DownloadOS streams a fleet's OS image to writer and returns its filename.
//
// The image carries a new balena key that can register devices to the fleet.
// That key stops working at 00:00 UTC on keyExpiry's UTC date, or never if keyExpiry is zero.
func (b *cloudClient) DownloadOS(
	ctx context.Context, writer io.Writer, fleet string,
	deviceType DeviceType, version string, keyExpiry time.Time, headerSetter HeaderSetter,
) (string, error) {
	flt, err := b.GetFleet(ctx, fleet)
	if err != nil {
		return "", err
	}

	queryParams := map[string]string{
		"deviceType":      string(deviceType),
		"appId":           fmt.Sprintf("%d", flt.ID),
		"fileType":        ".zip",
		"version":         version,
		"network":         "ethernet",
		"developmentMode": "false",
	}
	if !keyExpiry.IsZero() {
		queryParams["provisioningKeyExpiryDate"] = keyExpiry.UTC().Format(time.DateOnly)
	}

	response, err := b.httpClient.R().
		SetContext(ctx).
		SetQueryParams(queryParams).
		SetDoNotParseResponse(true).
		Get("/download")
	if err != nil {
		return "", fmt.Errorf("failed performing request to download os: %w", err)
	}
	defer response.RawResponse.Body.Close()

	if response.IsError() {
		// SetDoNotParseResponse leaves response.Body() empty, so read the raw body instead.
		body, cut, readErr := readErrorBody(response.RawResponse.Body)
		if readErr != nil {
			return "", fmt.Errorf(
				"error downloading os: status code(%d), reading response body: %w",
				response.StatusCode(), readErr,
			)
		}

		var truncated string
		if cut {
			truncated = errorBodyTruncated
		}

		return "", fmt.Errorf(
			"error downloading os: status code(%d) %s%s", response.StatusCode(), body, truncated,
		)
	}

	var filename string
	contentDisposition := response.Header().Get("Content-Disposition")
	if contentDisposition != "" {
		_, params, err := mime.ParseMediaType(contentDisposition)
		if err == nil {
			filename = params["filename"]
		}
	}

	if filename == "" {
		filename = string(deviceType) + fleet + ".zip"
	}

	filename = strings.ReplaceAll(filename, "balena-cloud-", "")

	// Set headers if HeaderSetter is provided
	if headerSetter != nil {
		headerSetter.SetHeader("Content-Disposition", fmt.Sprintf("attachment; filename=%s", filename))
		headerSetter.SetHeader("Content-Type", response.Header().Get("Content-Type"))
	}

	_, err = io.Copy(writer, response.RawResponse.Body)
	if err != nil {
		return "", fmt.Errorf("failed copying response body to writer: %w", err)
	}

	return filename, nil
}

// func (b *CloudClient) ConfigureOSImage(
// 	ctx context.Context,
// 	file, fleet, version string,
// ) error {
// 	cmd := exec.CommandContext(ctx, "balena",
// 		"os", "configure", file,
// 		"--version", version,
// 		"--config-network", "ethernet",
// 		"--fleet", fleet,
// 	)

// 	var dumpOut bytes.Buffer
// 	var dumpErr bytes.Buffer
// 	cmd.Stdout = &dumpOut
// 	cmd.Stderr = &dumpErr

// 	err := cmd.Run()
// 	if err != nil {
// 		fmt.Println(dumpOut.String())
// 		fmt.Println(dumpErr.String())
// 		return fmt.Errorf("failed configuring os image: %w", err)
// 	}

// 	return nil
// }

func (b *cloudClient) MoveDeviceToFleet(
	ctx context.Context,
	balenaDeviceUUID, fleetName string,
) error {
	if !IsValidBalenaDeviceUUID(balenaDeviceUUID) {
		return ErrInvalidBalenaDeviceUUID
	}

	fleet, err := b.GetFleet(ctx, fleetName)
	if err != nil {
		return err
	}

	deviceID, err := b.GetDeviceID(ctx, balenaDeviceUUID)
	if err != nil {
		return fmt.Errorf("failed getting device(%s) ID: %w", balenaDeviceUUID, err)
	}

	response, err := b.httpClient.R().
		SetContext(ctx).
		SetBody(map[string]interface{}{
			"belongs_to__application": fleet.ID,
		}).
		Patch("/v6/device(" + strconv.Itoa(deviceID) + ")")
	if err != nil {
		return fmt.Errorf("failed to perform request to move device(%s) to fleet(%s): %w", balenaDeviceUUID, fleetName, err)
	}

	if response.IsError() {
		return fmt.Errorf("error trying to move device(%s) to fleet(%s): %s", balenaDeviceUUID, fleetName, response.Body())
	}

	return nil
}

func (b *cloudClient) EnablePublicDeviceURL(
	ctx context.Context,
	balenaDeviceUUID string,
) error {
	if !IsValidBalenaDeviceUUID(balenaDeviceUUID) {
		return ErrInvalidBalenaDeviceUUID
	}

	id, err := b.GetDeviceID(ctx, balenaDeviceUUID)
	if err != nil {
		return fmt.Errorf("failed getting device(%s) ID: %w", balenaDeviceUUID, err)
	}

	response, err := b.httpClient.R().
		SetContext(ctx).
		SetBody(map[string]interface{}{
			"is_web_accessible": true,
		}).
		Patch("/v6/device(" + strconv.Itoa(id) + ")")
	if err != nil {
		return fmt.Errorf("failed to perform request to enable public device url(%s): %w", balenaDeviceUUID, err)
	}

	if response.IsError() {
		return fmt.Errorf("error trying to enable public device url(%s): %s", balenaDeviceUUID, response.Body())
	}

	return nil
}

func (b *cloudClient) HostLogin(token string) error {
	cmd := exec.Command("balena", "login", "--token", token)

	var dumpOut, dumpErr bytes.Buffer
	cmd.Stdout = &dumpOut
	cmd.Stderr = &dumpErr

	if err := cmd.Run(); err != nil {
		return fmt.Errorf("failed to login to Balena: %w", err)
	}

	return nil
}

func (b *cloudClient) GetFleetReleases(
	ctx context.Context,
	name string,
) ([]Release, error) {
	fleet, err := b.GetFleet(ctx, name)
	if err != nil {
		return nil, err
	}

	response, err := b.httpClient.R().
		SetContext(ctx).
		SetResult(Response[Release]{}).
		Get("/v6/release?$filter=belongs_to__application%20eq%20" + strconv.Itoa(fleet.ID) + "&" + OrderByCreatedAtQuerySelector + "&" + FleetReleasesQuerySelect)
	if err != nil {
		return nil, fmt.Errorf("failed performing request to get fleet %s(%d) releases: %w", name, fleet.ID, err)
	}

	if response.IsError() {
		return nil, fmt.Errorf("error getting fleet %s(%d) releases: %s", name, fleet.ID, response.Body())
	}

	balenaResult := response.Result().(*Response[Release])
	if len(balenaResult.D) == 0 {
		return nil, ErrResourceNotFound
	}
	return balenaResult.D, nil
}

func (b *cloudClient) PinDeviceToRelease(
	ctx context.Context,
	balenaDeviceUUID string,
	releaseID int,
) error {
	if releaseID <= 0 {
		return ErrInvalidReleaseID
	}
	if !IsValidBalenaDeviceUUID(balenaDeviceUUID) {
		return ErrInvalidBalenaDeviceUUID
	}

	response, err := b.httpClient.R().
		SetContext(ctx).
		SetBody(map[string]interface{}{
			"should_be_running__release": releaseID,
		}).
		Patch("/v6/device(uuid='" + balenaDeviceUUID + "')")
	if err != nil {
		return fmt.Errorf("failed performing request to pin device(%s) to release(%d): %w", balenaDeviceUUID, releaseID, err)
	}

	if response.IsError() {
		return fmt.Errorf("error trying to pin device(%s) to release(%d): %s", balenaDeviceUUID, releaseID, response.Body())
	}

	return nil
}

func (b *cloudClient) Purge(
	ctx context.Context,
	balenaDeviceUUID string,
	force bool,
) error {
	if !IsValidBalenaDeviceUUID(balenaDeviceUUID) {
		return ErrInvalidBalenaDeviceUUID
	}

	dev, err := b.GetDeviceDetails(ctx, balenaDeviceUUID)
	if err != nil {
		return fmt.Errorf("error purging device(%s): failed getting device details: %w", balenaDeviceUUID, err)
	}

	if len(dev.BelongsToApplication) == 0 {
		return fmt.Errorf("error purging device(%s): no belongs_to__application returned from API", balenaDeviceUUID)
	}

	// This is the fleet id
	fleetID := dev.BelongsToApplication[0].ID

	body := map[string]interface{}{
		"uuid": balenaDeviceUUID,
	}
	if force {
		body["data"] = map[string]interface{}{"force": true}
	}

	response, err := b.httpClient.R().
		SetContext(ctx).
		SetBody(body).
		Post(fmt.Sprintf("/supervisor/v2/applications/%d/purge", fleetID))
	if err != nil {
		return fmt.Errorf("error purging device(%s): request failed: %w", balenaDeviceUUID, err)
	}

	if response.IsError() {
		return fmt.Errorf("error purging device(%s): %s", balenaDeviceUUID, response.Body())
	}

	return nil
}
